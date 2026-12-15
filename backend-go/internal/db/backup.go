package db

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Backup writes a consistent copy of the database of url (a sqlite:/// URL, as Open takes) to dest, or to stdout
// when dest is "-": SQLite's VACUUM INTO, which reads one snapshot while the server may go on writing (the update
// script's backup, which ran Python's sqlite3 backup in the container before). The database is opened read-only and
// must exist; the copy is written next to dest first, so dest is either the whole copy or untouched.
func Backup(url, dest string, stdout io.Writer) error {
	path, ok := strings.CutPrefix(url, "sqlite:///")
	if !ok || path == "" || path == ":memory:" {
		return fmt.Errorf("backup: DATABASE_URL %q is not a sqlite:/// URL of a file", url)
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	dir := os.TempDir()
	if dest != "-" {
		dir = filepath.Dir(dest)
	}
	tmp, err := os.MkdirTemp(dir, ".inventory-backup-")
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, "inventory.db")

	conn, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer conn.Close()
	if _, err := conn.Exec("VACUUM INTO ?", copyPath); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if dest != "-" {
		if err := os.Rename(copyPath, dest); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		return nil
	}
	f, err := os.Open(copyPath)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer f.Close()
	if _, err := io.Copy(stdout, f); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}
