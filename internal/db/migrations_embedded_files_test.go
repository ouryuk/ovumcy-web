package db

import (
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// addColumnTokenPattern finds the ADD COLUMN token pair anywhere in a chunk. It
// is deliberately independent of the runner's own anchored detection: the
// structural guard below decides for itself that a statement is an ADD COLUMN
// and then requires the runner to agree.
var addColumnTokenPattern = regexp.MustCompile(`(?i)\bADD\s+COLUMN\b`)

func TestOpenSQLiteAppliesEmbeddedMigrationsOnCleanDatabase(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "ovumcy-clean.db")
	database := openSQLiteForMigrationBootstrapTest(t, databasePath)

	assertUsersSchemaReconciled(t, database)
	assertSymptomTypesSchemaReconciled(t, database)
	assertDailyLogsSchemaReconciled(t, database)
	assertOIDCLogoutStateSchemaReconciled(t, database)
	assertAppStateSchema(t, database)
	assertNormalizedEmailIndexExists(t, database)
	assertCalendarFeedSelectorUniqueIndexExists(t, database)
	assertAllEmbeddedMigrationsApplied(t, database)
}

// TestEmbeddedSQLiteMigrationAddColumnStatementsAreRecognizedByTheRunner is the
// structural guard behind SQLite migration idempotency. SQLite has no
// `ADD COLUMN IF NOT EXISTS`, so re-running a migration is safe only because the
// runner skips an ADD COLUMN whose column already exists. That skip is driven by
// one anchored pattern over the statement chunks splitSQLStatements produces,
// and those chunks carry the file's prose header, so a detection that cannot see
// past a leading comment silently stops protecting the first ADD COLUMN of every
// migration that opens with one.
//
// Walking the whole embedded set turns that into a structural regression rather
// than a per-file fix: a future migration whose ADD COLUMN sits behind prose is
// caught here instead of at an operator's boot.
func TestEmbeddedSQLiteMigrationAddColumnStatementsAreRecognizedByTheRunner(t *testing.T) {
	migrations, err := loadEmbeddedMigrations(DriverSQLite)
	if err != nil {
		t.Fatalf("load embedded migrations: %v", err)
	}

	inspected := 0
	for _, migration := range migrations {
		for index, statement := range splitSQLStatements(migration.SQL) {
			if !statementCarriesAddColumnCode(statement) {
				continue
			}
			inspected++

			tableName, columnName, recognized := parseAddColumnStatement(statement)
			if !recognized {
				t.Errorf(
					"%s statement %d carries an ADD COLUMN the runner does not recognize, so the already-exists skip never applies to it and a re-run fails on a duplicate column: %q",
					migration.Name, index, firstStatementLineForTest(statement),
				)
				continue
			}
			if tableName == "" || columnName == "" {
				t.Errorf(
					"%s statement %d resolved to an empty table/column pair (table=%q column=%q), so the skip would probe the wrong schema object: %q",
					migration.Name, index, tableName, columnName, firstStatementLineForTest(statement),
				)
			}
		}
	}

	// Positive anchor: a walk that matches nothing passes just as well when the
	// detection is dead, so require the set to actually contain ADD COLUMNs.
	if inspected == 0 {
		t.Fatal("expected the SQLite migration set to contain ADD COLUMN statements, found none — this guard would have passed vacuously")
	}
}

// statementCarriesAddColumnCode reports whether a statement chunk contains real
// ADD COLUMN code rather than prose about one. Whole `--` comment lines are
// dropped first, so a header sentence describing the runner's skip does not
// count as a statement.
func statementCarriesAddColumnCode(statement string) bool {
	codeLines := make([]string, 0)
	for _, line := range strings.Split(statement, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		codeLines = append(codeLines, line)
	}
	return addColumnTokenPattern.MatchString(strings.Join(codeLines, "\n"))
}

// firstStatementLineForTest returns the first line of a chunk that is neither
// blank nor a comment, so a failure names the offending SQL instead of dumping a
// forty-line prose header.
func firstStatementLineForTest(statement string) string {
	for _, line := range strings.Split(statement, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		return trimmed
	}
	return strings.TrimSpace(statement)
}

// TestMigrationReappliesWhenItsSchemaMigrationsRecordIsMissing covers the boot
// consequence of the guard above. The trigger is narrow but real: a database
// that carries the column while its schema_migrations row is absent — a restore
// from a backup taken before the row was written, or an operator pruning the
// table — makes the runner replay the migration. It must complete instead of
// failing the whole boot on `duplicate column name`.
//
// 032 opens with a prose header, so its ADD COLUMN reaches the detection behind
// a comment. 031's ALTER is bare and is the positive anchor: it exercises the
// same delete-record-and-reopen harness through the path that always matched, so
// a green 032 cannot be credited to a harness that never re-applies anything.
func TestMigrationReappliesWhenItsSchemaMigrationsRecordIsMissing(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		version string
		table   string
		column  string
	}{
		{name: "comment-prefixed ALTER (032)", version: "032", table: "users", column: "calendar_feed_verifier_mac"},
		{name: "bare ALTER (031)", version: "031", table: "oidc_logout_states", column: "user_id"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			databasePath := filepath.Join(t.TempDir(), "ovumcy-reapply-"+testCase.version+".db")
			database := openSQLiteForMigrationBootstrapTest(t, databasePath)

			if !database.Migrator().HasColumn(testCase.table, testCase.column) {
				t.Fatalf("expected %s.%s to exist after a clean boot", testCase.table, testCase.column)
			}

			if err := database.Exec(
				`DELETE FROM schema_migrations WHERE version = ?`, testCase.version,
			).Error; err != nil {
				t.Fatalf("delete migration %s record: %v", testCase.version, err)
			}

			sqlDB, err := database.DB()
			if err != nil {
				t.Fatalf("get sql db handle: %v", err)
			}
			if err := sqlDB.Close(); err != nil {
				t.Fatalf("close sql db: %v", err)
			}

			reopened, err := OpenDatabase(Config{Driver: DriverSQLite, SQLitePath: databasePath})
			if err != nil {
				t.Fatalf(
					"expected migration %s to re-apply cleanly with %s.%s already present, but boot failed — the runner did not recognize its ADD COLUMN as skippable: %v",
					testCase.version, testCase.table, testCase.column, err,
				)
			}
			reopenedSQLDB, err := reopened.DB()
			if err != nil {
				t.Fatalf("get reopened sql db handle: %v", err)
			}
			t.Cleanup(func() { _ = reopenedSQLDB.Close() })

			if !reopened.Migrator().HasColumn(testCase.table, testCase.column) {
				t.Fatalf("expected %s.%s to survive the re-applied migration %s", testCase.table, testCase.column, testCase.version)
			}
			assertAllEmbeddedMigrationsApplied(t, reopened)
		})
	}
}

// TestParseAddColumnStatementSeesPastLeadingComments pins the detection
// semantics directly: leading prose is skipped, comment text is never parsed as
// SQL, and anything that is not an ADD COLUMN stays unrecognized (and therefore
// executes untouched).
func TestParseAddColumnStatementSeesPastLeadingComments(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		statement  string
		wantTable  string
		wantColumn string
		wantOK     bool
	}{
		{
			name:       "bare ALTER",
			statement:  "ALTER TABLE users ADD COLUMN week_starts_on TEXT NOT NULL DEFAULT 'sunday'",
			wantTable:  "users",
			wantColumn: "week_starts_on",
			wantOK:     true,
		},
		{
			name:       "ALTER behind a prose header",
			statement:  "-- Week-start display preference.\n--\n-- Mentions ADD COLUMN in prose.\n\nALTER TABLE users ADD COLUMN week_starts_on TEXT",
			wantTable:  "users",
			wantColumn: "week_starts_on",
			wantOK:     true,
		},
		{
			name:       "quoted identifiers normalize",
			statement:  "-- header\n\nALTER TABLE \"users\" ADD COLUMN \"week_starts_on\" TEXT",
			wantTable:  "users",
			wantColumn: "week_starts_on",
			wantOK:     true,
		},
		{
			name:      "comment naming a statement is not one",
			statement: "-- ALTER TABLE users ADD COLUMN never_created TEXT\n-- second line of prose\n",
			wantOK:    false,
		},
		{
			name:      "comment-only chunk without a trailing newline",
			statement: "-- a split inside prose leaves a comment fragment behind",
			wantOK:    false,
		},
		{
			name:      "non-ALTER statement stays unrecognized",
			statement: "-- header\n\nCREATE UNIQUE INDEX IF NOT EXISTS idx_users_calendar_feed_selector ON users (calendar_feed_selector)",
			wantOK:    false,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			tableName, columnName, ok := parseAddColumnStatement(testCase.statement)
			if ok != testCase.wantOK {
				t.Fatalf("parseAddColumnStatement() recognized=%t, want %t", ok, testCase.wantOK)
			}
			if tableName != testCase.wantTable || columnName != testCase.wantColumn {
				t.Fatalf("parseAddColumnStatement() = (%q, %q), want (%q, %q)", tableName, columnName, testCase.wantTable, testCase.wantColumn)
			}
		})
	}
}

// TestEmbeddedMigrationSetsMatchAcrossDialects keeps the two dialect trees
// aligned. A migration added to one engine and forgotten in the other is
// otherwise invisible on a machine without the Postgres container: the SQLite
// bootstrap stays green, and the divergence only surfaces where the missing
// version is needed.
//
// It compares LABELS ONLY — version and file name — and nothing here looks at
// what a file does. Two same-named migrations that write opposite effects, or
// one that writes nothing at all where its twin rewrites every row, pass this
// test by construction. The effect axis is covered by two other guards, and the
// broader claim may not be read off this one:
// TestEveryEffectFreeMigrationFileIsDeclaredDeliberate below refuses a file that
// silently does nothing, and TestMigratedSchemasMatchAcrossDialects
// (schema_parity_test.go) compares the schema the two trees actually produce.
func TestEmbeddedMigrationSetsMatchAcrossDialects(t *testing.T) {
	sqliteSet := embeddedMigrationIdentitiesForTest(t, DriverSQLite)
	postgresSet := embeddedMigrationIdentitiesForTest(t, DriverPostgres)

	if len(sqliteSet) == 0 {
		t.Fatal("expected the SQLite migration set to be non-empty")
	}
	if !reflect.DeepEqual(sqliteSet, postgresSet) {
		t.Fatalf("migration sets diverge across engines: sqlite=%v postgres=%v", sqliteSet, postgresSet)
	}
}

func embeddedMigrationIdentitiesForTest(t *testing.T, driver Driver) []string {
	t.Helper()

	migrations, err := loadEmbeddedMigrations(driver)
	if err != nil {
		t.Fatalf("load embedded %s migrations: %v", driver, err)
	}

	identities := make([]string, 0, len(migrations))
	for _, migration := range migrations {
		identities = append(identities, migration.Version+"/"+migration.Name)
	}
	return identities
}

// deliberateNoOpMigrationFiles declares, per file, every embedded migration the
// runner executes without changing anything — keyed "<dialect>/<version>", each
// with the reason that file is allowed to do nothing.
//
// A version exists in both trees under the same name, so a file that does
// nothing is indistinguishable from its twin by name alone; that is exactly the
// hole TestEmbeddedMigrationSetsMatchAcrossDialects leaves open. Silence is what
// this list removes: doing nothing on one engine is often right, but it is never
// something a reader should have to infer from the SQL.
//
// The declaration lives here and NOT as a marker line inside the .sql, because an
// applied migration is immutable — a marker would mean editing a file that has
// already run on every existing installation. What the file itself carries is
// prose; what the guard reads is this list, and every entry paraphrases the
// reason its file already states.
//
// An entry is a hole in "both trees do the same work", so it may only be added
// with the reason the asymmetry is legitimate. A stale entry fails just as an
// undeclared file does: once the file grows a statement with an effect, the
// exemption has to go with it.
var deliberateNoOpMigrationFiles = map[string]string{
	// 003 rebuilds the SQLite daily_logs table to make symptom_ids nullable and
	// to drop the table-level CHECK on flow. The Postgres tree creates
	// daily_logs in that shape to begin with, so there is nothing to reconcile
	// on this engine.
	"postgres/003": "the reconciled daily_logs shape — nullable symptom_ids, no CHECK on flow — is what the Postgres tree already creates, so only SQLite has a table to rebuild",

	// 019 rewrites every stored date to canonical UTC-midnight TEXT. That shape
	// exists only on SQLite, where glebarez stores DATE columns as TEXT and a
	// legacy row may still carry the request locale's offset. This is the pair
	// the identity comparison was green about while one side rewrote every row
	// and the other ran `SELECT 1;`.
	"postgres/019": "Postgres DATE columns hold a calendar day without offset metadata, so the glebarez TEXT-DATE canonicalization has no legacy shape to rewrite here",

	// 035 restates the users.auto_period_fill DEFAULT. SQLite has no ALTER
	// COLUMN, and users is the parent every child foreign key points at, so
	// restating it there would mean a copy/swap of the account table inside the
	// runner's transaction — a real risk to the account rows for a literal
	// nothing reads. The file states this at length; the entry records it.
	"sqlite/035": "SQLite has no ALTER COLUMN and rebuilding users would cascade every child row, while no insert path omits the column — models.DefaultAutoPeriodFill decides what a new account gets, asserted on both engines by TestNewAccountsCarryAutoPeriodFillOff",
}

// bareSelectStatementPattern matches a statement whose first keyword is SELECT.
// Anchored, so an INSERT ... SELECT or a CREATE TABLE ... AS SELECT — both of
// which write — never match on the SELECT they carry further in.
var bareSelectStatementPattern = regexp.MustCompile(`(?is)^SELECT\b`)

// selectIntoStatementPattern spots the one SELECT form that is not a bare read:
// Postgres `SELECT ... INTO <table>` creates a table. Matching INTO anywhere in
// the statement is deliberately over-eager — misreading a writing statement as
// effect-free is the failure that matters here, and the opposite direction only
// costs an entry in the list above.
var selectIntoStatementPattern = regexp.MustCompile(`(?is)\bINTO\b`)

// TestEveryEffectFreeMigrationFileIsDeclaredDeliberate refuses a migration file
// that runs no statement with an effect unless the file is declared in
// deliberateNoOpMigrationFiles with its reason.
//
// This is the effect half the label comparison cannot reach. Two files under one
// version and one name may hold opposite amounts of work — migration 019
// rewrites every stored date on SQLite and is a bare `SELECT 1;` on Postgres —
// and the identity comparison is green about both. Emptiness is the cheapest
// form of divergence to produce by accident (a version added to one tree and
// stubbed out in the other to keep the sets aligned) and the cheapest to state
// deliberately, so it is the axis this guard pins.
//
// It reads the embedded files through the runner's own splitter and comment
// stripper, so what it judges is what the runner would actually execute — not a
// second opinion about the text.
func TestEveryEffectFreeMigrationFileIsDeclaredDeliberate(t *testing.T) {
	assertMigrationEffectClassifierAnswersBothWays(t)

	effectFreeFiles := make(map[string]string)
	totalFiles := 0

	for _, driver := range []Driver{DriverSQLite, DriverPostgres} {
		migrations, err := loadEmbeddedMigrations(driver)
		if err != nil {
			t.Fatalf("load embedded %s migrations: %v", driver, err)
		}
		for _, migration := range migrations {
			totalFiles++
			if migrationRunsNothingWithAnEffect(migration) {
				effectFreeFiles[string(driver)+"/"+migration.Version] = migration.Name
			}
		}
	}

	// Loader sanity, not a classifier anchor: the classifier is anchored on
	// fixtures above, before any of the live trees is read.
	if totalFiles == 0 {
		t.Fatal("read no embedded migration files at all — the loader is broken, not the migrations")
	}
	if len(effectFreeFiles) == totalFiles {
		t.Fatalf("all %d embedded migration files were classified as effect-free — no migration tree can be that, so the reading of the trees is wrong before any of it is judged", totalFiles)
	}

	for _, fileKey := range sortedMigrationKeys(effectFreeFiles) {
		if strings.TrimSpace(deliberateNoOpMigrationFiles[fileKey]) != "" {
			continue
		}
		t.Errorf("migration %s (%s) runs no statement with an effect and is not declared as deliberate: a file that silently does nothing is a divergence from its same-named twin in the other dialect tree until someone writes down why it is not — give the tree that lacks the work its statement, or record the file in deliberateNoOpMigrationFiles with the reason", fileKey, effectFreeFiles[fileKey])
	}

	for _, fileKey := range sortedMigrationKeys(deliberateNoOpMigrationFiles) {
		if _, stillEffectFree := effectFreeFiles[fileKey]; stillEffectFree {
			continue
		}
		t.Errorf("deliberateNoOpMigrationFiles declares %s a deliberate no-op, but that file is no longer one — either the file gained a statement with an effect, or its version was dropped from the tree; remove the entry, so the list keeps naming only live exemptions", fileKey)
	}
}

// assertMigrationEffectClassifierAnswersBothWays anchors
// migrationRunsNothingWithAnEffect on two migrations this test owns — one that
// does nothing, one that adds a column — and refuses to go on unless it answers
// each correctly. The fixtures double as the classifier's definition: this is
// what "runs nothing with an effect" is being taken to mean.
//
// It deliberately reads NEITHER the live trees NOR deliberateNoOpMigrationFiles.
// An earlier version anchored on the live data — "some embedded file must have
// come back effect-free" — gated on the exemption list being non-empty, and the
// stale-exemption loop is precisely what empties that list, one entry at a time,
// as each declared file gains real work. In that end state a classifier
// refactored into always answering "has an effect" would leave effectFreeFiles
// empty, the exemption list empty, and both reporting loops iterating over
// nothing: a green test measuring nothing, with the next `SELECT 1;` twin
// shipping undeclared. A guard's own self-check may not depend on the data it
// judges, so the anchor is fixtures.
func assertMigrationEffectClassifierAnswersBothWays(t *testing.T) {
	t.Helper()

	for _, fixture := range []struct {
		Name        string
		Migration   embeddedMigration
		RunsNothing bool
	}{
		{
			Name: "a file whose only statement is a bare read runs nothing",
			Migration: embeddedMigration{
				Version: "900",
				Order:   900,
				Name:    "900_recorded_for_version_parity.sql",
				// No semicolon in the prose: the runner splits on every `;`,
				// including one inside the leading comment block, so a prose
				// semicolon leaves a fragment behind that is neither comment
				// nor statement. The fixture is written the way a migration
				// file has to be written.
				SQL: "-- Recorded for version parity. This engine has no work to do.\n\nSELECT 1;\n",
			},
			RunsNothing: true,
		},
		{
			Name: "a file that adds a column does not",
			Migration: embeddedMigration{
				Version: "901",
				Order:   901,
				Name:    "901_add_a_column.sql",
				SQL:     "-- Add the column the day editor reads.\n\nALTER TABLE daily_logs ADD COLUMN pregnancy_test TEXT NOT NULL DEFAULT 'none';\n",
			},
			RunsNothing: false,
		},
	} {
		classified := migrationRunsNothingWithAnEffect(fixture.Migration)
		if classified == fixture.RunsNothing {
			continue
		}
		t.Fatalf("classifier anchor %q: migrationRunsNothingWithAnEffect(%s) = %t, want %t — the classifier no longer answers both ways, so every judgement this test makes below it is unmeasured", fixture.Name, fixture.Migration.Name, classified, fixture.RunsNothing)
	}
}

// migrationRunsNothingWithAnEffect reports whether a migration file executes no
// statement that can change schema or data.
//
// The split and the comment strip are the runner's own (splitSQLStatements,
// stripLeadingSQLComments), so a chunk that is nothing but a prose header — what
// a file's trailing comment block becomes after the split — is correctly seen as
// no statement rather than as an unrecognized one. A file with no statement left
// at all is effect-free too: pure prose runs nothing.
//
// Effect-free means every remaining statement is a bare read. Anything the
// classifier does not recognize as a bare read counts as having an effect, so an
// unfamiliar statement can only ever make a file look busier than it is.
func migrationRunsNothingWithAnEffect(migration embeddedMigration) bool {
	for _, statement := range splitSQLStatements(migration.SQL) {
		body := strings.TrimSpace(stripLeadingSQLComments(statement))
		if body == "" {
			continue
		}
		if !bareSelectStatementPattern.MatchString(body) {
			return false
		}
		if selectIntoStatementPattern.MatchString(body) {
			return false
		}
	}
	return true
}

// sortedMigrationKeys returns a keyed migration map's keys in a stable order, so
// several undeclared or stale files report in the same sequence on every run.
func sortedMigrationKeys(files map[string]string) []string {
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// TestNoEmbeddedMigrationCutsItsOwnProseInHalf holds the one convention every
// migration file in this tree depends on and nothing enforced.
//
// splitSQLStatements splits the raw SQL on `;` WITHOUT stripping comments, so a
// semicolon inside comment text ends the chunk there. What happens next depends
// on what follows it ON THAT LINE, and only one of the two outcomes is a defect:
//
//   - nothing follows it. The chunk that ends is comment-only, both engines
//     accept a comment-only statement, and the next chunk starts on the next
//     line — which is either more comment or the real SQL. Three shipped files
//     already do this at the end of a `-- Rollback: …;` line and are correct.
//   - text follows it. The `--` that opened the comment went with the previous
//     chunk, so the remainder of the sentence starts the next one as bare SQL,
//     and the engine answers `near "…": syntax error` naming words the author
//     wrote as English, on a migration that read fine in review.
//
// The second is one ordinary compound sentence away in every file, now that
// every file opens with a long prose header, and until this sweep the rule
// lived only in the closing paragraph of the files that happened to repeat it.
//
// The fix belongs in the runner or in the file, and this guard deliberately
// takes the file's side: making the splitter comment-aware changes how every
// migration that has already run on every installation is parsed, which is a
// larger blast radius than the convention it would replace. It is also why the
// guard is written to the narrow rule rather than to "no semicolon in prose" —
// applied migrations are immutable, so a sweep that condemned the three
// harmless ones could never be made to pass.
func TestNoEmbeddedMigrationCutsItsOwnProseInHalf(t *testing.T) {
	assertCommentSemicolonScannerAnswersBothWays(t)

	filesRead := 0
	for _, driver := range []Driver{DriverSQLite, DriverPostgres} {
		migrations, err := loadEmbeddedMigrations(driver)
		if err != nil {
			t.Fatalf("load embedded %s migrations: %v", driver, err)
		}
		for _, migration := range migrations {
			filesRead++
			lines := commentSemicolonLines(migration.SQL)
			if len(lines) == 0 {
				continue
			}
			t.Errorf("migration %s/%s cuts a comment line in half on line(s) %v: the runner splits statements on every `;` without stripping comments, so the words after that semicolon start the next chunk as bare SQL and the engine reports a syntax error naming prose — rewrite the sentence without the semicolon, or end the line there", driver, migration.Name, lines)
		}
	}
	if filesRead == 0 {
		t.Fatal("read no embedded migration files at all — the loader is broken, not the migrations")
	}
}

// assertCommentSemicolonScannerAnswersBothWays anchors the scanner on fixtures
// this test owns, before either live tree is read. The set it judges is
// expected to be clean forever, so an anchor taken from the live files would
// stop measuring anything the moment the sweep started passing — which is
// immediately.
func assertCommentSemicolonScannerAnswersBothWays(t *testing.T) {
	t.Helper()

	for _, fixture := range []struct {
		Name    string
		SQL     string
		Flagged []int
	}{
		{
			Name:    "a compound sentence in a prose header is found",
			SQL:     "-- Adds the column; and explains why.\n\nSELECT 1;\n",
			Flagged: []int{1},
		},
		{
			Name:    "ordinary prose is left alone",
			SQL:     "-- Adds the column and explains why.\n\nSELECT 1;\n",
			Flagged: []int{},
		},
		{
			Name:    "a semicolon that ends a comment line is left alone",
			SQL:     "-- Rollback: CREATE INDEX idx ON daily_logs(date);\n\nDROP INDEX idx;\n",
			Flagged: []int{},
		},
		{
			Name:    "a compound sentence in a trailing note is found",
			SQL:     "SELECT 1; -- and a note; with more after it\n",
			Flagged: []int{1},
		},
		{
			Name:    "two dashes inside a string literal are not a comment",
			SQL:     "UPDATE users SET email = '--a;b' WHERE id = 1;\n",
			Flagged: []int{},
		},
	} {
		got := commentSemicolonLines(fixture.SQL)
		if len(got) == len(fixture.Flagged) && (len(got) == 0 || got[0] == fixture.Flagged[0]) {
			continue
		}
		t.Fatalf("scanner anchor %q: commentSemicolonLines() = %v, want %v — the scanner no longer answers both ways, so the sweep below measures nothing", fixture.Name, got, fixture.Flagged)
	}
}

// commentSemicolonLines returns the 1-based lines on which comment text carries
// a `;` with more text after it on the same line — the form that turns the rest
// of the sentence into the next chunk's opening SQL. A semicolon that ends the
// line is not reported: it only closes the chunk early, and what closes is
// comment-only.
//
// A `--` inside a single-quoted literal starts no comment, which is what keeps
// a data-fixing migration from being reported for the contents of a string it
// writes.
func commentSemicolonLines(sqlText string) []int {
	flagged := make([]int, 0)
	for offset, line := range strings.Split(sqlText, "\n") {
		inLiteral := false
		for index := range len(line) {
			if line[index] == '\'' {
				inLiteral = !inLiteral
				continue
			}
			if inLiteral || line[index] != '-' {
				continue
			}
			if index+1 >= len(line) || line[index+1] != '-' {
				continue
			}
			comment := line[index:]
			if cut := strings.Index(comment, ";"); cut >= 0 && strings.TrimSpace(comment[cut+1:]) != "" {
				flagged = append(flagged, offset+1)
			}
			break
		}
	}
	return flagged
}

// assertAppStateSchema pins the app_state key/value table created by migration
// 028 (issue #125): the table and its key/value/updated_at columns must exist
// after migrations on this engine.
func assertAppStateSchema(t *testing.T, database *gorm.DB) {
	t.Helper()

	if !database.Migrator().HasTable("app_state") {
		t.Fatal("expected app_state table to exist after migrations")
	}
	for _, column := range []string{"key", "value", "updated_at"} {
		if !database.Migrator().HasColumn("app_state", column) {
			t.Fatalf("expected app_state.%s column to exist after migrations", column)
		}
	}
}
