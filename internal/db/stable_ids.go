package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/pressly/goose/v3"
)

// Migration 370 makes artist, album and track ids permanent. A plain INTEGER
// PRIMARY KEY hands a deleted newest row's id to the next insert, and anything
// filed under that id (catalogue names, artwork attempts, cached names, edit
// history) then describes the wrong entry. It also removes what earlier
// deletions left behind.
//
// It is written in Go because rebuilding a table needs foreign keys off on the
// same connection, or dropping the old table would cascade to its rows.
func init() {
	goose.AddNamedMigrationNoTxContext("00370_stable_ids.go", stableIDs, nil)
}

var stableTables = []string{"artist", "recording", "release"}

// filedByID are the tables whose rows name an entity without a foreign key.
var filedByID = []struct{ table, kindCol, idCol string }{
	{"entity_name", "entity_type", "entity_id"},
	{"artwork_try", "entity_type", "entity_id"},
	{"external_link", "entity_type", "entity_id"},
	{"link_rejection", "entity_type", "entity_id"},
	{"alias", "kind", "entity_id"},
	{"alias_rejection", "kind", "entity_id"},
	{"search_name", "kind", "entity_id"},
	{"merge_candidate", "kind", "entity_id"},
	{"merge_candidate", "kind", "other_id"},
	{"merge_rejection", "kind", "entity_id"},
	{"merge_rejection", "kind", "other_id"},
}

func stableIDs(ctx context.Context, d *sql.DB) error {
	c, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer c.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys=ON`)

	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := brokenKeys(ctx, tx)
	if err != nil {
		return err
	}
	for _, t := range stableTables {
		if err := stabilise(ctx, tx, t); err != nil {
			return fmt.Errorf("rebuild %s: %w", t, err)
		}
	}
	if err := dropLeftovers(ctx, tx); err != nil {
		return err
	}
	after, err := brokenKeys(ctx, tx)
	if err != nil {
		return err
	}
	if after > before {
		return fmt.Errorf("rebuild broke %d foreign keys", after-before)
	}
	return tx.Commit()
}

func brokenKeys(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&n)
	return n, err
}

// stabilise rebuilds table with AUTOINCREMENT and starts its counter above
// every id the database still mentions, deleted ones included.
func stabilise(ctx context.Context, tx *sql.Tx, table string) error {
	var create string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&create); err != nil {
		return err
	}
	var extra []string // indexes and triggers go with the old table
	rows, err := tx.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE tbl_name=? AND type IN ('index','trigger') AND sql IS NOT NULL`, table)
	if err != nil {
		return err
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		extra = append(extra, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	body := strings.Index(create, "(")
	if body < 0 || strings.Count(create, "INTEGER PRIMARY KEY,") != 1 {
		return fmt.Errorf("unexpected definition: %s", create)
	}
	rebuilt := "CREATE TABLE " + table + "_new " +
		strings.Replace(create[body:], "INTEGER PRIMARY KEY,", "INTEGER PRIMARY KEY AUTOINCREMENT,", 1)

	high := []string{
		`SELECT MAX(id) AS id FROM ` + table,
		`SELECT MAX(entity_id) FROM edit_log WHERE entity_type='` + table + `'`,
	}
	for _, f := range filedByID {
		high = append(high, `SELECT MAX(`+f.idCol+`) FROM `+f.table+` WHERE `+f.kindCol+`='`+table+`'`)
	}
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM (`+strings.Join(high, " UNION ALL ")+`)`).Scan(&last); err != nil {
		return err
	}
	// Entries an edit deleted appear only inside its logged changes.
	var logged int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(json_extract(c.value, '$.k.id')), 0)
		FROM edit_log e, json_each(e.before_json) c
		WHERE e.before_json IS NOT NULL AND json_extract(c.value, '$.t') = ?`, table).Scan(&logged); err != nil {
		return err
	}

	stmts := []string{
		rebuilt,
		`INSERT INTO ` + table + `_new SELECT * FROM ` + table,
		`DROP TABLE ` + table,
		`ALTER TABLE ` + table + `_new RENAME TO ` + table,
	}
	stmts = append(stmts, extra...)
	stmts = append(stmts,
		`DELETE FROM sqlite_sequence WHERE name='`+table+`'`,
		fmt.Sprintf(`INSERT INTO sqlite_sequence (name, seq) VALUES ('%s', %d)`, table, max(last, logged)),
		// Looked up again for whatever takes the entry's place, so never kept.
		// Every way of deleting an entry passes through here.
		`CREATE TRIGGER `+table+`_forget_lookups AFTER DELETE ON `+table+` BEGIN
			DELETE FROM entity_name WHERE entity_type='`+table+`' AND entity_id=OLD.id;
			DELETE FROM artwork_try WHERE entity_type='`+table+`' AND entity_id=OLD.id;
		END`)
	for _, s := range stmts {
		if _, err := tx.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// dropLeftovers removes rows filed under a deleted entry, and those a newer
// entry took over with the id.
func dropLeftovers(ctx context.Context, tx *sql.Tx) error {
	var stmts []string
	for _, t := range stableTables {
		for _, f := range filedByID {
			stmts = append(stmts, `DELETE FROM `+f.table+` WHERE `+f.kindCol+`='`+t+`' AND `+f.idCol+` NOT IN (SELECT id FROM `+t+`)`)
		}
		// Older than the entry itself.
		for table, at := range map[string]string{"entity_name": "created_at", "artwork_try": "tried_at"} {
			stmts = append(stmts, `DELETE FROM `+table+` WHERE entity_type='`+t+`' AND `+at+` <
				(SELECT created_at FROM `+t+` WHERE id=`+table+`.entity_id)`)
		}
	}
	for _, s := range stmts {
		if _, err := tx.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}
