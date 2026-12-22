package storage

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// ErrCorrupt marks a stored value that cannot be read.
var ErrCorrupt = errors.New("stored value cannot be read")

// decColumn and timeColumn receive the amounts and times that SQLite keeps as
// text. An unreadable value fails the Scan, and with it the whole operation: a
// damaged balance must never be shown or traded on as zero. dec and parseTime
// accept only these types, so an unchecked string does not compile.
//
// Empty text and NULL mean "not set" and read as zero.
type decColumn struct {
	text  string
	value decimal.Decimal
}

type timeColumn struct {
	text  string
	value time.Time
}

func dec(c decColumn) decimal.Decimal { return c.value }

func parseTime(c timeColumn) time.Time { return c.value }

// ptr is nil for a time that is not set.
func (c timeColumn) ptr() *time.Time {
	if c.text == "" {
		return nil
	}
	t := c.value
	return &t
}

func (c *decColumn) Scan(src any) error {
	text, err := columnText(src)
	if err != nil {
		return err
	}
	return c.UnmarshalText([]byte(text))
}

func (c *timeColumn) Scan(src any) error {
	text, err := columnText(src)
	if err != nil {
		return err
	}
	return c.UnmarshalText([]byte(text))
}

// UnmarshalText also covers amounts inside stored JSON.
func (c *decColumn) UnmarshalText(b []byte) error {
	*c = decColumn{text: string(b)}
	if len(b) == 0 {
		return nil
	}
	value, err := decimal.NewFromString(c.text)
	if err != nil {
		return fmt.Errorf("%w: number %q", ErrCorrupt, c.text)
	}
	c.value = value
	return nil
}

func (c *timeColumn) UnmarshalText(b []byte) error {
	*c = timeColumn{text: string(b)}
	if len(b) == 0 {
		return nil
	}
	value, err := time.Parse(time.RFC3339Nano, c.text)
	if err != nil {
		return fmt.Errorf("%w: time %q", ErrCorrupt, c.text)
	}
	c.value = value
	return nil
}

// Value writes a column back exactly as it was read.
func (c decColumn) Value() (driver.Value, error)  { return c.text, nil }
func (c timeColumn) Value() (driver.Value, error) { return c.text, nil }

func columnText(src any) (string, error) {
	switch v := src.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	case int64, float64:
		return fmt.Sprint(v), nil
	case time.Time:
		return v.Format(time.RFC3339Nano), nil
	default:
		return "", fmt.Errorf("%w: unexpected type %T", ErrCorrupt, src)
	}
}
