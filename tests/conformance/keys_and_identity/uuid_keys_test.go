package keys_and_identity

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/stretchr/testify/require"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/internal/testdb"
)

// GuidCustomer has a UUID key in SQL Server's uniqueidentifier column.
type GuidCustomer struct {
	ID    uuid.UUID
	Email string
	Ref   *uuid.UUID
}

func (GuidCustomer) Configure(b *ant.ModelBuilder[GuidCustomer]) {
	b.Table("guid_customers")
	ant.GenerateKey(b, &GuidCustomers.ID, uuid.New)
}

var GuidCustomers = ant.Fields[GuidCustomer]()

// GuidTicket's key is made by the database, NEWID(), and read back.
type GuidTicket struct {
	ID    uuid.UUID `ant:"default=NEWID()"`
	Title string
}

func (GuidTicket) Configure(b *ant.ModelBuilder[GuidTicket]) { b.Table("guid_tickets") }

type GuidDB struct {
	ant.Context
	Customers ant.Table[GuidCustomer]
	Tickets   ant.Table[GuidTicket]
}

var GuidTickets = ant.Fields[GuidTicket]()

// A uuid.UUID read from a uniqueidentifier is the UUID that was written: SQL
// Server's driver gives its bytes in another order, and every key read came
// back as another UUID, so a tracked save failed with a false conflict (#373).
func TestConformanceUUIDInUniqueidentifier(t *testing.T) {
	testdb.ForOnly(t, []string{"sqlserver"}, func(t *testing.T, target testdb.Target) {
		ctx := t.Context()

		for _, stmt := range []string{
			"CREATE TABLE guid_customers (id UNIQUEIDENTIFIER PRIMARY KEY, email NVARCHAR(100) NOT NULL, ref UNIQUEIDENTIFIER NULL)",
			"CREATE TABLE guid_tickets (id UNIQUEIDENTIFIER NOT NULL DEFAULT NEWID() PRIMARY KEY, title NVARCHAR(100) NOT NULL)",
		} {
			_, err := target.DB.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}

		db, err := ant.Open[GuidDB](ctx, target.Dialect, target.DSN)
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })

		ref := uuid.New()
		c := &GuidCustomer{Email: "ana@example.com", Ref: &ref}
		require.NoError(t, db.Customers.Insert(ctx, c))

		got, err := db.Customers.Where(ant.Eq(&GuidCustomers.Email, "ana@example.com")).First(ctx)
		require.NoError(t, err)
		require.Equal(t, c.ID, got.ID)
		require.Equal(t, ref, *got.Ref)

		n, err := db.Customers.Where(ant.Eq(&GuidCustomers.ID, got.ID)).Count(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 1, n)

		s := ant.Session(db)
		cust, err := s.Customers.Find(ctx, c.ID)
		require.NoError(t, err)

		cust.Email = "ana.new@example.com"

		require.NoError(t, s.SaveChanges(ctx))

		ticket := &GuidTicket{Title: "first"}
		require.NoError(t, db.Tickets.Insert(ctx, ticket))
		require.NotEqual(t, uuid.Nil, ticket.ID)

		stored, err := db.Tickets.Find(ctx, ticket.ID)
		require.NoError(t, err, "the key read back is the stored one")
		require.Equal(t, ticket.ID, stored.ID)
	})
}

// GuidShelf and GuidGenre are joined through guid_shelf_genres, whose keys are
// uniqueidentifiers too.
type GuidShelf struct {
	ID     uuid.UUID
	Genres []GuidGenre
}

func (GuidShelf) Configure(b *ant.ModelBuilder[GuidShelf]) {
	b.Table("guid_shelves")
	ant.GenerateKey(b, &GuidShelves.ID, uuid.New)

	b.ManyToMany(&GuidShelves.Genres).
		Through("guid_shelf_genres").
		PivotColumns("shelf_id", "genre_id")
}

var GuidShelves = ant.Fields[GuidShelf]()

type GuidGenre struct {
	ID uuid.UUID
}

func (GuidGenre) Configure(b *ant.ModelBuilder[GuidGenre]) {
	b.Table("guid_genres")
	ant.GenerateKey(b, &GuidGenres.ID, uuid.New)
}

var GuidGenres = ant.Fields[GuidGenre]()

// GuidShapes holds one value in each shape a Go field can give a UUID.
type GuidShapes struct {
	ID      int64
	Plain   uuid.UUID
	Pointer *uuid.UUID
	Null    sql.Null[uuid.UUID]
	Own     uuid.NullUUID
	Driver  mssql.UniqueIdentifier
	None    sql.Null[uuid.UUID]
}

func (GuidShapes) Configure(b *ant.ModelBuilder[GuidShapes]) { b.Table("guid_shapes") }

var GuidShape = ant.Fields[GuidShapes]()

type GuidShelfDB struct {
	ant.Context
	Shelves ant.Table[GuidShelf]
	Genres  ant.Table[GuidGenre]
	Shapes  ant.Table[GuidShapes]
}

// Every way of reading a row gives the UUID that was written, in every shape,
// and the driver's own type, which puts the bytes in order itself, is not turned
// round a second time (#373).
func TestConformanceUUIDShapesInUniqueidentifier(t *testing.T) {
	testdb.ForOnly(t, []string{"sqlserver"}, func(t *testing.T, target testdb.Target) {
		ctx := t.Context()

		for _, stmt := range []string{
			"CREATE TABLE guid_shelves (id UNIQUEIDENTIFIER PRIMARY KEY)",
			"CREATE TABLE guid_genres (id UNIQUEIDENTIFIER PRIMARY KEY)",
			"CREATE TABLE guid_shelf_genres (shelf_id UNIQUEIDENTIFIER NOT NULL, genre_id UNIQUEIDENTIFIER NOT NULL)",
			`CREATE TABLE guid_shapes (
				id BIGINT IDENTITY PRIMARY KEY,
				plain UNIQUEIDENTIFIER NOT NULL,
				pointer UNIQUEIDENTIFIER NULL,
				[null] UNIQUEIDENTIFIER NULL,
				own UNIQUEIDENTIFIER NULL,
				driver UNIQUEIDENTIFIER NOT NULL,
				none UNIQUEIDENTIFIER NULL
			)`,
		} {
			_, err := target.DB.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}

		db, err := ant.Open[GuidShelfDB](ctx, target.Dialect, target.DSN)
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })

		id := uuid.New()
		want := GuidShapes{
			Plain:   id,
			Pointer: &id,
			Null:    sql.Null[uuid.UUID]{V: id, Valid: true},
			Own:     uuid.NullUUID{UUID: id, Valid: true},
			Driver:  mssql.UniqueIdentifier(id),
		}
		require.NoError(t, db.Shapes.Insert(ctx, &want))

		// Two rows, so a destination used again for the next row is swapped once.
		second := want
		second.ID = 0
		require.NoError(t, db.Shapes.Insert(ctx, &second))

		rows, err := db.Shapes.OrderBy(&GuidShape.ID).All(ctx)
		require.NoError(t, err)
		require.Equal(t, []*GuidShapes{&want, &second}, rows)

		scalars, err := ant.Raw[uuid.UUID](db, "SELECT plain FROM guid_shapes").All(ctx)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{id, id}, scalars)

		plucked, err := ant.Pluck(ctx, db.Shapes.Query(), &GuidShape.Plain)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{id, id}, plucked)

		shelf := &GuidShelf{Genres: []GuidGenre{{}, {}}}
		require.NoError(t, db.Shelves.Insert(ctx, shelf))

		found, err := db.Shelves.Include(&GuidShelves.Genres).Find(ctx, shelf.ID)
		require.NoError(t, err)
		require.ElementsMatch(t, shelf.Genres, found.Genres)
	})
}

// GuidTenant has a UUID key, and GuidInvoice keeps it in a string field.
type GuidTenant struct {
	ID       uuid.UUID
	Invoices []GuidInvoice
}

func (GuidTenant) Configure(b *ant.ModelBuilder[GuidTenant]) {
	b.Table("guid_tenants")
	ant.GenerateKey(b, &GuidTenants.ID, uuid.New)
}

var GuidTenants = ant.Fields[GuidTenant]()

type GuidInvoice struct {
	ID       int64
	TenantID string
	Tenant   *GuidTenant
	Note     sql.NullString
}

func (GuidInvoice) Configure(b *ant.ModelBuilder[GuidInvoice]) { b.Table("guid_invoices") }

var GuidInvoices = ant.Fields[GuidInvoice]()

type GuidTenantDB struct {
	ant.Context
	Tenants  ant.Table[GuidTenant]
	Invoices ant.Table[GuidInvoice]
}

// A string read from a uniqueidentifier is the UUID's text, as on the other
// databases, not its 16 bytes, so a relation on a string key finds its rows
// (#626).
func TestConformanceStringFromUniqueidentifier(t *testing.T) {
	testdb.ForOnly(t, []string{"sqlserver"}, func(t *testing.T, target testdb.Target) {
		ctx := t.Context()

		for _, stmt := range []string{
			"CREATE TABLE guid_tenants (id UNIQUEIDENTIFIER PRIMARY KEY)",
			`CREATE TABLE guid_invoices (
				id BIGINT IDENTITY PRIMARY KEY,
				tenant_id UNIQUEIDENTIFIER NOT NULL,
				note UNIQUEIDENTIFIER NULL
			)`,
		} {
			_, err := target.DB.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}

		db, err := ant.Open[GuidTenantDB](ctx, target.Dialect, target.DSN)
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })

		const text = "6b4a92ea-848c-4268-9ee4-931a8592a9dc"

		read, err := ant.Raw[string](db, "SELECT CAST('"+text+"' AS uniqueidentifier)").First(ctx)
		require.NoError(t, err)
		require.Equal(t, text, *read)

		// Bytes under 0x10 keep their leading zeros.
		const low = "0a050b01-0c02-4003-8e04-0506070809aa"

		lowRead, err := ant.Raw[string](db, "SELECT CAST('"+low+"' AS uniqueidentifier)").First(ctx)
		require.NoError(t, err)
		require.Equal(t, low, *lowRead)

		nullable, err := ant.Raw[sql.NullString](db,
			"SELECT CAST('"+strings.ToUpper(text)+"' AS uniqueidentifier)").First(ctx)
		require.NoError(t, err)
		require.Equal(t, sql.NullString{String: text, Valid: true}, *nullable)

		none, err := ant.Raw[*string](db, "SELECT CAST(NULL AS uniqueidentifier)").First(ctx)
		require.NoError(t, err)
		require.Nil(t, *none)

		tenant := &GuidTenant{}
		require.NoError(t, db.Tenants.Insert(ctx, tenant))

		invoice := &GuidInvoice{
			TenantID: tenant.ID.String(),
			Note:     sql.NullString{String: tenant.ID.String(), Valid: true},
		}
		require.NoError(t, db.Invoices.Insert(ctx, invoice))

		got, err := db.Invoices.Find(ctx, invoice.ID)
		require.NoError(t, err)
		require.Equal(t, tenant.ID.String(), got.TenantID)
		require.Equal(t, invoice.Note, got.Note)

		tenants, err := db.Tenants.Include(&GuidTenants.Invoices).All(ctx)
		require.NoError(t, err)
		require.Len(t, tenants, 1)
		require.Len(t, tenants[0].Invoices, 1)

		invoices, err := db.Invoices.IncludeOne(&GuidInvoices.Tenant).All(ctx)
		require.NoError(t, err)
		require.Len(t, invoices, 1)
		require.NotNil(t, invoices[0].Tenant)
		require.Equal(t, tenant.ID, invoices[0].Tenant.ID)
	})
}
