//go:build cgo

package omemo

import (
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"go.mau.fi/util/dbutil"
)

func TestSQLStoreSQLite(t *testing.T) {
	db, err := dbutil.NewWithDialect("file:"+t.TempDir()+"/omemo.db?_txlock=immediate", "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	testSQLStore(t, db)
}
