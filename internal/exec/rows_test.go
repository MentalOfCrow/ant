package exec

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/stretchr/testify/require"
)

// An error rows end with names its statement, once, whichever executor ran it.
func TestLateErrorNamesItsStatement(t *testing.T) {
	late := errors.New("duplicate key")
	c := &Config{Detailed: true}

	err := c.named(&fakeRows{err: late}, "INSERT INTO t").Err()
	require.ErrorIs(t, err, late)

	failed, ok := errors.AsType[*Error](err)
	require.True(t, ok)
	require.Equal(t, "INSERT INTO t", failed.SQL)
	require.Equal(t, "duplicate key [sql: INSERT INTO t]", err.Error())

	again := c.named(&fakeRows{err: err}, "another").Err()
	require.Same(t, failed, again, "an error that names its statement stays as it is")

	require.NoError(t, c.named(&fakeRows{}, "SELECT 1").Err())
}

type fakeExecutor struct {
	Executor
	rows Rows
}

func (f fakeExecutor) QueryContext(context.Context, string, ...any) (Rows, error) {
	return f.rows, nil
}

// Only a database that needs its rows wrapped pays for it.
func TestPlainWrapsRowsOnlyWhereNeeded(t *testing.T) {
	rows := &fakeRows{}

	for name, c := range map[string]struct {
		config Config
		wraps  bool
	}{
		"plain":       {Config{}, false},
		"late errors": {Config{LateErrors: true}, true},
		"GUIDs":       {Config{SwapsGUIDs: true}, true},
		"detailed":    {Config{Detailed: true}, true},
	} {
		got, err := Wrap(fakeExecutor{rows: rows}, c.config).QueryContext(t.Context(), "SELECT 1")
		require.NoError(t, err)

		_, wrapped := got.(*statementRows)
		require.Equal(t, c.wraps, wrapped, name)
	}
}

// Rows that cannot say their column types fail the scan rather than give a UUID
// in the wrong order.
func TestScanReportsMissingColumnTypes(t *testing.T) {
	closed := errors.New("rows closed")
	c := &Config{SwapsGUIDs: true}

	var id uuid.UUID

	require.ErrorIs(t, c.named(&fakeRows{columnsErr: closed}, "").Scan(&id), closed)
}

// Only a type that keeps the bytes as they come needs them put in order.
func TestCopiesGUID(t *testing.T) {
	for _, c := range []struct {
		dest any
		want bool
	}{
		{new(uuid.UUID), true},
		{new(*uuid.UUID), true},
		{new(sql.Null[uuid.UUID]), true},
		{new(uuid.NullUUID), true},
		{new(mssql.UniqueIdentifier), false},
		{new(*mssql.UniqueIdentifier), false},
		{new(sql.Null[mssql.UniqueIdentifier]), false},
		{new([]byte), false},
		{new(string), false},
		{new(any), false},
		{new([16]byte), false},
		{nil, false},
	} {
		require.Equal(t, c.want, copiesGUID(reflect.TypeOf(c.dest)), "%T", c.dest)
	}
}

// A string destination gets a uniqueidentifier's text; the other types keep the
// bytes as before (#626).
func TestTakesText(t *testing.T) {
	type key string

	for _, c := range []struct {
		dest any
		want bool
	}{
		{new(string), true},
		{new(*string), true},
		{new(key), true},
		{new(sql.NullString), true},
		{new(sql.Null[string]), true},
		{new(sql.Null[int64]), false},
		{new(uuid.UUID), false},
		{new([]byte), false},
		{new(any), false},
		{nil, false},
	} {
		require.Equal(t, c.want, takesText(reflect.TypeOf(c.dest)), "%T", c.dest)
	}
}

func TestGUIDTextWritesTheUUID(t *testing.T) {
	id := uuid.MustParse("6b4a92ea-848c-4268-9ee4-931a8592a9dc")
	// The driver gives the first three groups byte-reversed.
	given := []byte{0xea, 0x92, 0x4a, 0x6b, 0x8c, 0x84, 0x68, 0x42}
	given = append(given, id[8:]...)

	var s string
	require.NoError(t, guidText{&s}.Scan(given))
	require.Equal(t, id.String(), s)

	// A byte under 0x10 keeps its leading zero in every group.
	low := uuid.MustParse("0a050b01-0c02-4003-8e04-0506070809aa")
	swapped := []byte{low[3], low[2], low[1], low[0], low[5], low[4], low[7], low[6]}
	swapped = append(swapped, low[8:]...)
	require.NoError(t, guidText{&s}.Scan(swapped))
	require.Equal(t, low.String(), s)

	var null sql.NullString
	require.NoError(t, guidText{&null}.Scan(nil))
	require.False(t, null.Valid)
	require.NoError(t, guidText{&null}.Scan(given))
	require.Equal(t, sql.NullString{String: id.String(), Valid: true}, null)
}
