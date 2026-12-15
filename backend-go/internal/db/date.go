package db

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// dateLayout is how SQLAlchemy writes a Date to SQLite, and how the API sends one.
const dateLayout = "2006-01-02"

// Date is a date column (purchase date, warranty): scanned from the stored "YYYY-MM-DD" text, written the same way,
// sent in JSON as that text. The time of day is always midnight UTC.
type Date struct{ time.Time }

// NullDate is a nullable date column.
type NullDate = sql.Null[Date]

// Scan implements sql.Scanner. The driver may already have parsed a DATE column into a time.Time.
func (d *Date) Scan(src any) error {
	switch v := src.(type) {
	case time.Time:
		d.Time = time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC)
	case string:
		return d.parse(v)
	case []byte:
		return d.parse(string(v))
	default:
		return fmt.Errorf("db.Date: cannot scan %T", src)
	}
	return nil
}

func (d *Date) parse(s string) error {
	parsed, err := time.ParseInLocation(dateLayout, s, time.UTC)
	if err != nil {
		return fmt.Errorf("db.Date: %w", err)
	}
	d.Time = parsed
	return nil
}

// Value implements driver.Valuer.
func (d Date) Value() (driver.Value, error) {
	return d.Format(dateLayout), nil
}

// MarshalJSON sends "YYYY-MM-DD", as FastAPI sends a date.
func (d Date) MarshalJSON() ([]byte, error) {
	return []byte(`"` + d.Format(dateLayout) + `"`), nil
}

// errNotADate doesn't say what was sent: it ends up in the answer.
var errNotADate = errors.New("not a date (YYYY-MM-DD)")

// UnmarshalJSON takes only "YYYY-MM-DD". Where null is allowed, the field is a pointer or an opt.Of.
func (d *Date) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return errNotADate
	}
	if err := d.parse(text); err != nil {
		return errNotADate
	}
	return nil
}

// Schema describes it as FastAPI describes a date. A *Date that may be null is tagged `nullable:"true"`.
func (Date) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Format: "date"}
}
