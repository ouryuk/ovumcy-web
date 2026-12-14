package db

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	embeddedmigrations "github.com/ovumcy/ovumcy-web/migrations"
	"gorm.io/gorm"
)

// sqlLineCommentPrefix is the only comment form the migration set uses. Block
// comments (/* ... */) appear in no migration file and are deliberately not
// recognized: an unrecognized prefix simply leaves the statement unmatched, and
// an unmatched statement is executed exactly as before.
const sqlLineCommentPrefix = "--"

// removedTableMarker is how a migration declares that a table it drops is meant
// to stay gone, rather than being the middle of a table rebuild. It is quoted
// into the refusal below, so an operator who hits the check reads the exact
// line the migration is missing.
const removedTableMarker = "ovumcy:removes-table"

var migrationFilePattern = regexp.MustCompile(`^(\d+)_.*\.sql$`)
var addColumnStatementPattern = regexp.MustCompile(`(?i)^ALTER\s+TABLE\s+([^\s]+)\s+ADD\s+COLUMN\s+([^\s]+)\b`)
var dropTableStatementPattern = regexp.MustCompile(`(?i)^DROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([^\s;]+)`)
var dropColumnStatementPattern = regexp.MustCompile(`(?i)^ALTER\s+TABLE\s+([^\s]+)\s+DROP\s+(?:COLUMN\s+)?(?:IF\s+EXISTS\s+)?([^\s;]+)`)
var renameColumnStatementPattern = regexp.MustCompile(`(?i)^ALTER\s+TABLE\s+([^\s]+)\s+RENAME\s+(?:COLUMN\s+)?([^\s;]+)\s+TO\s+([^\s;]+)`)
var removedTableMarkerPattern = regexp.MustCompile(`(?im)^[ \t]*--[ \t]*` + regexp.QuoteMeta(removedTableMarker) + `[ \t]+([^\s;]+)[ \t]*$`)
var createUniqueIndexStatementPattern = regexp.MustCompile(`(?i)^CREATE\s+UNIQUE\s+INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?(\S+)\s+ON\s+([^\s(]+)\s*\(`)

// duplicateGroupReportLimit caps how many conflicting groups a refusal spells
// out. An operator needs enough to see the shape of the problem and to start
// fixing it, not a dump of the table.
const duplicateGroupReportLimit = 5

type embeddedMigration struct {
	Version string
	Order   int
	Name    string
	SQL     string
}

func applyEmbeddedMigrations(database *gorm.DB, driver Driver) error {
	if err := ensureSchemaMigrationsTable(database); err != nil {
		return err
	}

	migrations, err := loadEmbeddedMigrations(driver)
	if err != nil {
		return err
	}

	appliedVersions, err := loadAppliedMigrationVersions(database)
	if err != nil {
		return err
	}

	if err := refuseASchemaWrittenByANewerBinary(migrations, appliedVersions); err != nil {
		return err
	}

	for _, migration := range migrations {
		if _, alreadyApplied := appliedVersions[migration.Version]; alreadyApplied {
			continue
		}

		if err := refuseTableDropReplayOnANewerSchema(migration, appliedVersions); err != nil {
			return err
		}

		if err := applyMigration(database, migration); err != nil {
			return err
		}
	}

	return nil
}

// requireCurrentSchema is applyEmbeddedMigrations without the writes: it
// accepts only a database that has nothing left to apply and nothing newer.
func requireCurrentSchema(database *gorm.DB, driver Driver) error {
	migrations, err := loadEmbeddedMigrations(driver)
	if err != nil {
		return err // codecov:ignore -- defensive: the migrations are embedded in the binary
	}
	appliedVersions, err := loadAppliedMigrationVersions(database)
	if err != nil {
		return err
	}
	if err := refuseASchemaWrittenByANewerBinary(migrations, appliedVersions); err != nil {
		return err
	}
	for _, migration := range migrations {
		if _, applied := appliedVersions[migration.Version]; !applied {
			return fmt.Errorf("database schema is behind this binary (migration %s is pending): start the server once to apply it", migration.Version)
		}
	}
	return nil
}

func ensureSchemaMigrationsTable(database *gorm.DB) error {
	const createTableSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);`
	if err := database.Exec(createTableSQL).Error; err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}
	return nil
}

func loadEmbeddedMigrations(driver Driver) ([]embeddedMigration, error) {
	migrationDir := migrationDirForDriver(driver)

	entries, err := fs.ReadDir(embeddedmigrations.Files, migrationDir)
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	migrations := make([]embeddedMigration, 0, len(entries))
	seenVersions := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		fileName := strings.TrimSpace(entry.Name())
		matches := migrationFilePattern.FindStringSubmatch(fileName)
		if len(matches) != 2 {
			continue
		}

		version := matches[1]
		order, err := strconv.Atoi(version)
		if err != nil {
			return nil, fmt.Errorf("parse migration version from %s: %w", fileName, err)
		}

		if existing, exists := seenVersions[version]; exists {
			return nil, fmt.Errorf("duplicate migration version %s in %s and %s", version, existing, fileName)
		}
		seenVersions[version] = fileName

		rawSQL, err := fs.ReadFile(embeddedmigrations.Files, path.Join(migrationDir, fileName))
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", fileName, err)
		}

		migrations = append(migrations, embeddedMigration{
			Version: version,
			Order:   order,
			Name:    fileName,
			SQL:     string(rawSQL),
		})
	}

	sort.Slice(migrations, func(i, j int) bool {
		if migrations[i].Order == migrations[j].Order {
			return migrations[i].Name < migrations[j].Name
		}
		return migrations[i].Order < migrations[j].Order
	})

	return migrations, nil
}

func migrationDirForDriver(driver Driver) string {
	switch driver {
	case DriverPostgres:
		return "postgres"
	default:
		return "."
	}
}

type appliedMigrationVersion struct {
	Version string `gorm:"column:version"`
}

func loadAppliedMigrationVersions(database *gorm.DB) (map[string]struct{}, error) {
	rows := make([]appliedMigrationVersion, 0)
	if err := database.Raw(`SELECT version FROM schema_migrations`).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load applied migration versions: %w", err)
	}

	versions := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		versions[row.Version] = struct{}{}
	}
	return versions, nil
}

func applyMigration(database *gorm.DB, migration embeddedMigration) error {
	return database.Transaction(func(tx *gorm.DB) error {
		statements := splitSQLStatements(migration.SQL)
		if len(statements) == 0 {
			return errors.New("migration has no SQL statements")
		}

		columnsBefore, err := snapshotEveryTableColumns(tx)
		if err != nil {
			return fmt.Errorf("inspect migration %s: %w", migration.Name, err)
		}

		for _, statement := range statements {
			skip, err := shouldSkipStatement(tx, statement)
			if err != nil {
				return fmt.Errorf("inspect migration %s: %w", migration.Name, err)
			}
			if skip {
				continue
			}

			if err := refuseUniqueIndexOverExistingDuplicates(tx, migration, statement); err != nil {
				return err
			}

			if err := tx.Exec(statement).Error; err != nil {
				return fmt.Errorf("execute migration %s statement %q: %w", migration.Name, statement, err)
			}
		}

		if err := requireNoTableSilentlyNarrowed(tx, migration, columnsBefore, statements); err != nil {
			return err
		}

		if err := tx.Exec(
			`INSERT INTO schema_migrations(version, name) VALUES (?, ?)`,
			migration.Version,
			migration.Name,
		).Error; err != nil {
			return fmt.Errorf("record migration %s: %w", migration.Name, err)
		}

		return nil
	})
}

// tableColumnsBefore is one table as it stood before a migration ran.
type tableColumnsBefore struct {
	Table   string
	Columns []string
}

// refuseTableDropReplayOnANewerSchema stops a migration that DROPs a table from
// running against a database that already records a LATER migration as applied.
//
// The runner re-applies any migration whose schema_migrations row is missing —
// a restore from a backup taken before the row was written, or a pruned ledger
// — and for `ALTER TABLE ... ADD COLUMN` that is safe, because
// shouldSkipStatement drops the statement when the column is already there. A
// migration that reconciles a table by rebuilding it (create a replacement,
// copy, DROP the original, rename) has no such skip: its replacement table is
// the table as it looked AT THAT VERSION, so a replay on a schema that later
// migrations have widened copies the columns that version knew about and drops
// every column added after it, with the rows' values in them. On this schema
// migration 003 rebuilds daily_logs from the nine columns of migration 001 and
// would discard the eight health columns migrations 005-023 added.
//
// A recorded later version is proof the database moved past this migration:
// there is nothing left to apply, and the only thing a replay can do is
// destroy. Refusing runs no statement at all, so the database is left exactly
// as it was and the operator can restore the missing ledger row or the backup
// and boot again.
//
// It is dialect-neutral by construction — it reads the SQL of whichever tree
// the driver loaded — and therefore dormant on Postgres, whose 003 is a
// `SELECT 1;` because its bootstrap schema never needed the rebuild.
func refuseTableDropReplayOnANewerSchema(migration embeddedMigration, appliedVersions map[string]struct{}) error {
	droppedTables := tablesDroppedByMigration(migration)
	if len(droppedTables) == 0 {
		return nil
	}

	laterVersion, hasLaterVersion := highestAppliedVersionAfter(appliedVersions, migration.Order)
	if !hasLaterVersion {
		return nil
	}

	return fmt.Errorf(
		"refusing to re-apply migration %s: it drops table %s, and migration %s is already recorded as applied, so the database schema is newer than the one this migration rebuilds — re-applying it would discard the columns and values added after it. Nothing was executed and the database is unchanged; if migration %s is in fact applied, restore its schema_migrations row, otherwise restore from a backup",
		migration.Name,
		strings.Join(droppedTables, ", "),
		laterVersion,
		migration.Version,
	)
}

// refuseASchemaWrittenByANewerBinary stops a start whose database records
// migrations this binary does not carry — the downgrade case, which until now
// was silent: an older image booted against a newer schema, applied nothing,
// logged nothing, and served requests against columns and conventions it does
// not know about, writing rows a re-upgrade then has to reconcile.
//
// The evidence is one-directional and cheap: a ledger version numbered ABOVE
// every migration in this binary's own tree can only have been written by a
// later release. A recorded version this binary lacks but that is numbered
// BELOW its highest is not that: it is a migration the file set dropped, which
// the runner already tolerates, so it is left alone here too.
//
// What it cannot do is protect a downgrade to a release that predates the
// guard: the check lives in the binary being started, so an older image without
// it still boots silently. It closes the direction it can reach — every
// downgrade from this release onward — and the runbook keeps the caveat for the
// other one.
//
// Refusing runs no statement, so the database is untouched and the operator's
// remedy is to start the newer release again, or to restore a backup taken
// before the upgrade (migrations are forward-only; there is no down path).
func refuseASchemaWrittenByANewerBinary(migrations []embeddedMigration, appliedVersions map[string]struct{}) error {
	highestEmbeddedOrder := 0
	highestEmbeddedVersion := "none"
	for _, migration := range migrations {
		if migration.Order > highestEmbeddedOrder {
			highestEmbeddedOrder = migration.Order
			highestEmbeddedVersion = migration.Version
		}
	}

	newerVersions := make([]string, 0)
	for version := range appliedVersions {
		versionOrder, err := strconv.Atoi(strings.TrimSpace(version))
		if err != nil {
			continue
		}
		if versionOrder > highestEmbeddedOrder {
			newerVersions = append(newerVersions, version)
		}
	}
	if len(newerVersions) == 0 {
		return nil
	}
	sort.Strings(newerVersions)

	return fmt.Errorf(
		"refusing to start against a newer schema: the database records migration(s) %s as applied and this binary carries none of them — its own newest is %s. The schema was therefore written by a newer Ovumcy release than this one, and migrations are forward-only: there is no down path, and serving requests from an older binary against a newer schema writes rows the next upgrade has to reconcile. Nothing was executed and the database is unchanged; start the newer release again, or restore a backup taken before that upgrade. Runbook: docs/self-hosted.md, \"Downgrade Caveats\"",
		strings.Join(newerVersions, ", "),
		highestEmbeddedVersion,
	)
}

// highestAppliedVersionAfter returns the highest recorded migration version
// numbered above order. A ledger row whose version is not a number is ignored
// rather than treated as newer: it cannot be ordered against the file set.
func highestAppliedVersionAfter(appliedVersions map[string]struct{}, order int) (string, bool) {
	highestVersion := ""
	highestOrder := order
	for version := range appliedVersions {
		versionOrder, err := strconv.Atoi(strings.TrimSpace(version))
		if err != nil {
			continue
		}
		if versionOrder > highestOrder {
			highestOrder = versionOrder
			highestVersion = version
		}
	}
	return highestVersion, highestVersion != ""
}

func splitSQLStatements(sqlText string) []string {
	rawParts := strings.Split(sqlText, ";")
	statements := make([]string, 0, len(rawParts))
	for _, rawPart := range rawParts {
		statement := strings.TrimSpace(rawPart)
		if statement == "" {
			continue
		}
		statements = append(statements, statement)
	}
	return statements
}

func shouldSkipStatement(database *gorm.DB, statement string) (bool, error) {
	tableName, columnName, isAddColumn := parseAddColumnStatement(statement)
	if !isAddColumn {
		return false, nil
	}

	exists, err := tableColumnExists(database, tableName, columnName)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// parseAddColumnStatement reports whether a statement chunk is an
// `ALTER TABLE ... ADD COLUMN ...`, returning the table and column it targets.
// It is the single detection used by the already-exists skip that gives SQLite
// (which has no ADD COLUMN IF NOT EXISTS) its migration idempotency, so it has
// to see past the prose header that splitSQLStatements leaves attached to the
// first statement of a file.
func parseAddColumnStatement(statement string) (tableName string, columnName string, isAddColumn bool) {
	matches := addColumnStatementPattern.FindStringSubmatch(stripLeadingSQLComments(statement))
	if len(matches) != 3 {
		return "", "", false
	}
	return normalizeSQLIdentifier(matches[1]), normalizeSQLIdentifier(matches[2]), true
}

// stripLeadingSQLComments drops the leading blank and `--` comment lines of a
// statement chunk and returns the rest verbatim.
//
// splitSQLStatements splits on `;` without stripping comments, so the first
// chunk of a migration that opens with a prose header is the header plus the
// statement. The detection regex is anchored at ^, so that chunk never matched
// and the skip silently did not apply to the file's first ADD COLUMN.
//
// Only whole leading lines are removed. Comment text can therefore never be
// parsed as part of a statement: a header line that mentions ALTER or ADD
// COLUMN is discarded with its line rather than matched, and a trailing comment
// on a code line is left where it is for the executor. Nothing after the first
// line of SQL is touched.
func stripLeadingSQLComments(statement string) string {
	remainder := statement
	for {
		remainder = strings.TrimLeftFunc(remainder, unicode.IsSpace)
		if !strings.HasPrefix(remainder, sqlLineCommentPrefix) {
			return remainder
		}
		lineEnd := strings.IndexByte(remainder, '\n')
		if lineEnd < 0 {
			return ""
		}
		remainder = remainder[lineEnd+1:]
	}
}

func tableColumnExists(database *gorm.DB, tableName string, columnName string) (bool, error) {
	return database.Migrator().HasColumn(tableName, columnName), nil
}

func normalizeSQLIdentifier(identifier string) string {
	normalized := strings.TrimSpace(identifier)
	normalized = strings.Trim(normalized, "\"`[]")
	return strings.TrimSpace(normalized)
}
