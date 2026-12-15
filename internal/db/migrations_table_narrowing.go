package db

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// snapshotEveryTableColumns records the columns of EVERY table there is, read
// before the migration's first statement runs.
//
// It is the second half of the destructive-replay guard and covers the case the
// version comparison cannot see: a database that lost its schema_migrations
// content entirely records no later version, so the whole set replays from 001
// with nothing to compare against. The post-condition below then measures the
// effect itself.
//
// It measures every table rather than the tables the migration textually DROPs,
// because the DROP is an idiom and not the invariant. SQLite has two ways to
// rebuild a table, and the invariant has to hold for both:
//
//	CREATE TABLE t_new (…); INSERT INTO t_new SELECT … FROM t; DROP TABLE t;
//	ALTER TABLE t_new RENAME TO t;                       -- migrations 003, 024
//
//	ALTER TABLE t RENAME TO t_old; CREATE TABLE t (…);
//	INSERT INTO t SELECT … FROM t_old; DROP TABLE t_old; -- the rename-first form
//
// The second narrows t exactly as the first does, and a check keyed on the
// dropped name sees nothing: t_old does not exist yet when the snapshot is
// taken, and t is never dropped at all. Reading the whole schema is what makes
// the guard about the effect instead of about the spelling.
//
// The cost is one column read per table per APPLIED migration, and it lands
// only where a migration actually applies: a boot with nothing to do never
// reaches applyMigration, because applyEmbeddedMigrations skips on the ledger
// first, so a running instance pays nothing. Priced on this host 2026-08-20,
// 20 clean SQLite bootstraps of the whole set each: mean 300 ms with the
// snapshot against 113 ms without, best 218 ms against 88 ms — roughly 150 ms
// added once, at install or at an upgrade that applies the whole set. On
// Postgres the difference did not separate from container startup (9.3 s
// against 14.3 s, in the wrong direction). Keyed on the schema rather than on
// the statement text on purpose: a textual precondition for taking the
// snapshot would have to enumerate the ways a table can lose a column, which
// is the assumption that let the rename-first form through.
func snapshotEveryTableColumns(database *gorm.DB) ([]tableColumnsBefore, error) {
	tables, err := database.Migrator().GetTables()
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}

	snapshot := make([]tableColumnsBefore, 0, len(tables))
	for _, table := range tables {
		columns, err := tableColumnNames(database, table)
		if err != nil {
			return nil, err
		}
		snapshot = append(snapshot, tableColumnsBefore{Table: normalizeSQLIdentifier(table), Columns: columns})
	}
	return snapshot, nil
}

// requireNoTableSilentlyNarrowed fails the migration — and, being inside its
// transaction, rolls back every statement it ran — when a table lost a column,
// or the table itself, without the migration having said so.
//
// Both losses are expressible, and each escape hatch is a thing the author
// writes out by hand and names:
//
//   - a column removed by an explicit `ALTER TABLE t DROP COLUMN c` in this
//     migration's own SQL is the visible form of that intent and is allowed;
//   - a table removed on purpose carries the marker line
//     `-- ovumcy:removes-table <name>` (see removedTableMarkerPattern), which
//     names the one table it authorizes.
//
// A bare `DROP TABLE t` is deliberately NOT an authorization: it is the middle
// of the rebuild idiom above, where the author's intent is to replace the
// table, not to remove it — reading it as consent is exactly how migration 003
// came to discard eight health columns while reporting success.
func requireNoTableSilentlyNarrowed(database *gorm.DB, migration embeddedMigration, columnsBefore []tableColumnsBefore, statements []string) error {
	removedOnPurpose := tablesRemovedOnPurpose(migration)
	accountedFor := columnsAccountedForByName(statements)

	for _, before := range columnsBefore {
		if !database.Migrator().HasTable(before.Table) {
			if _, authorized := removedOnPurpose[before.Table]; authorized {
				continue
			}
			return fmt.Errorf(
				"refusing migration %s: table %s is gone after it ran and the migration does not say it meant to remove it — a rebuild that drops a table must put it back. Nothing was written: the migration was rolled back and the database is unchanged. If the removal is intended, the migration must carry the line `-- %s %s`; if it is not, and migration %s is in fact already applied, restore its schema_migrations row, otherwise restore from a backup",
				migration.Name,
				before.Table,
				removedTableMarker,
				before.Table,
				migration.Version,
			)
		}

		columnsNow, err := tableColumnNames(database, before.Table)
		if err != nil {
			return fmt.Errorf("inspect migration %s: %w", migration.Name, err)
		}

		missing := missingColumnNames(before.Columns, columnsNow)
		missing = withoutAccountedForColumns(missing, accountedFor[before.Table])
		if len(missing) == 0 {
			continue
		}

		return fmt.Errorf(
			"refusing migration %s: table %s lost column(s) %s, which held data before it ran, and no statement in the migration drops or renames them — a rebuild recreates the table from the columns its own version knew about, so re-applying it on a newer schema discards everything added after it. Nothing was written: the migration was rolled back and the database is unchanged; if migration %s is in fact applied, restore its schema_migrations row, otherwise restore from a backup",
			migration.Name,
			before.Table,
			strings.Join(missing, ", "),
			migration.Version,
		)
	}

	return nil
}

// tablesRemovedOnPurpose returns the tables a migration declares it means to
// remove for good.
//
// The declaration is a comment line of its own naming ONE table:
//
//	-- ovumcy:removes-table register_pickup_tokens
//
// It lives in the migration because that is where the intent is, reviewed as
// one file with the statement that carries it out, and it cannot be written by
// accident: the marker is namespaced, it is not English, and it authorizes only
// the table it names — a migration that retires one table and rebuilds another
// still has to put the rebuilt one back. It is read from the raw SQL rather
// than from a statement chunk because the runner splits on `;` and a comment
// can land anywhere.
func tablesRemovedOnPurpose(migration embeddedMigration) map[string]struct{} {
	removed := make(map[string]struct{})
	for _, match := range removedTableMarkerPattern.FindAllStringSubmatch(migration.SQL, -1) {
		removed[normalizeSQLIdentifier(match[1])] = struct{}{}
	}
	return removed
}

// columnsAccountedForByName returns table -> the column names whose
// disappearance this migration explains in its own SQL. There are two visible
// forms of that intent and both engines support both:
//
//	ALTER TABLE t DROP COLUMN c            -- the column is retired
//	ALTER TABLE t RENAME COLUMN c TO other -- the column is still there, renamed
//
// A rename is not a loss: the values are under the new name, and refusing it
// would have the guard reporting a data loss that did not happen, which is the
// mirror of the defect it exists to catch. Only the OLD name of the statement
// is accounted for — renaming one column says nothing about the rest of the
// table, so a rebuild that quietly drops a second column is still refused.
//
// The `TO` clause is what separates a column rename from a TABLE rename:
// `ALTER TABLE t RENAME TO t_old` has no name before the TO and therefore
// matches nothing here, which matters because that statement is the first half
// of the rename-first rebuild idiom and must never authorize anything.
func columnsAccountedForByName(statements []string) map[string]map[string]struct{} {
	accountedFor := make(map[string]map[string]struct{})

	record := func(tableName string, columnName string) {
		table := normalizeSQLIdentifier(tableName)
		if accountedFor[table] == nil {
			accountedFor[table] = make(map[string]struct{})
		}
		accountedFor[table][normalizeSQLIdentifier(columnName)] = struct{}{}
	}

	for _, statement := range statements {
		body := stripLeadingSQLComments(statement)
		if matches := dropColumnStatementPattern.FindStringSubmatch(body); len(matches) == 3 {
			record(matches[1], matches[2])
			continue
		}
		if matches := renameColumnStatementPattern.FindStringSubmatch(body); len(matches) == 4 {
			record(matches[1], matches[2])
		}
	}
	return accountedFor
}

// withoutAccountedForColumns removes from missing the column names whose
// disappearance the migration itself explained.
func withoutAccountedForColumns(missing []string, accountedFor map[string]struct{}) []string {
	if len(accountedFor) == 0 {
		return missing
	}

	kept := make([]string, 0, len(missing))
	for _, name := range missing {
		if _, explained := accountedFor[name]; explained {
			continue
		}
		kept = append(kept, name)
	}
	return kept
}

// tablesDroppedByMigration returns, in file order and without repeats, the
// tables a migration removes with DROP TABLE.
func tablesDroppedByMigration(migration embeddedMigration) []string {
	dropped := make([]string, 0)
	seenTables := make(map[string]struct{})
	for _, statement := range splitSQLStatements(migration.SQL) {
		tableName, isDropTable := parseDropTableStatement(statement)
		if !isDropTable {
			continue
		}
		if _, alreadySeen := seenTables[tableName]; alreadySeen {
			continue
		}
		seenTables[tableName] = struct{}{}
		dropped = append(dropped, tableName)
	}
	return dropped
}

// parseDropTableStatement reports whether a statement chunk is a
// `DROP TABLE ...`, returning the table it removes. Like the ADD COLUMN
// detection it reads past the prose header splitSQLStatements leaves attached
// to the first statement of a chunk, and for the same reason: the regex is
// anchored at ^, so a comment line above the statement would hide it.
func parseDropTableStatement(statement string) (tableName string, isDropTable bool) {
	matches := dropTableStatementPattern.FindStringSubmatch(stripLeadingSQLComments(statement))
	if len(matches) != 2 {
		return "", false
	}
	return normalizeSQLIdentifier(matches[1]), true
}

// tableColumnNames reads one table's column names, lowercased, through the same
// migrator the runner already uses for the ADD COLUMN skip, so one reader
// serves both engines.
func tableColumnNames(database *gorm.DB, tableName string) ([]string, error) {
	columnTypes, err := database.Migrator().ColumnTypes(tableName)
	if err != nil {
		return nil, fmt.Errorf("read columns of table %s: %w", tableName, err)
	}

	names := make([]string, 0, len(columnTypes))
	for _, columnType := range columnTypes {
		names = append(names, strings.ToLower(strings.TrimSpace(columnType.Name())))
	}
	return names, nil
}

// missingColumnNames returns the entries of before that are absent from after,
// in their original order.
func missingColumnNames(before []string, after []string) []string {
	present := make(map[string]struct{}, len(after))
	for _, name := range after {
		present[name] = struct{}{}
	}

	missing := make([]string, 0)
	for _, name := range before {
		if _, exists := present[name]; !exists {
			missing = append(missing, name)
		}
	}
	return missing
}
