package dbio

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func sqlServerEndpoint() Endpoint {
	return Endpoint{
		Type:     TypeSQLServer,
		Host:     "127.0.0.1",
		Port:     1433,
		Database: "History",
		Username: "sa",
		Password: "p@ss:/?#%",
		Table:    "dbo.T_HISTORY",
	}
}

func TestSQLServerConnectStringEscapesCredentials(t *testing.T) {
	d := sqlServerDialect{}
	dsn, err := d.connectString(sqlServerEndpoint())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "sqlserver" || u.Host != "127.0.0.1:1433" {
		t.Fatalf("unexpected DSN: %s", dsn)
	}
	password, ok := u.User.Password()
	if !ok || password != "p@ss:/?#%" || u.User.Username() != "sa" {
		t.Fatalf("credentials were not escaped correctly: %s", dsn)
	}
	if u.Query().Get("database") != "History" || u.Query().Get("encrypt") != "disable" {
		t.Fatalf("unexpected DSN options: %s", dsn)
	}
}

func TestSQLServerEndpointValidation(t *testing.T) {
	ep := sqlServerEndpoint()
	if err := ep.Validate(); err != nil {
		t.Fatal(err)
	}
	ep.Table = ""
	if err := ep.Validate(); err == nil {
		t.Fatal("sync endpoint without table must fail")
	}
	if err := ep.ValidateConnect(); err != nil {
		t.Fatalf("SQL connection endpoint should not require table: %v", err)
	}
	ep.Database = " "
	if err := ep.ValidateConnect(); err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("SQL Server database must be required, got %v", err)
	}
}

func TestSQLServerIdentifierQuoting(t *testing.T) {
	d := sqlServerDialect{}
	if got := d.quoteIdent("odd]name"); got != "[odd]]name]" {
		t.Fatalf("unexpected quoted identifier: %s", got)
	}
	ep := sqlServerEndpoint()
	ep.Table = "T_HISTORY"
	if got := d.quoteTable(ep); got != "[dbo].[T_HISTORY]" {
		t.Fatalf("unexpected default schema: %s", got)
	}
	ep.Table = "custom.T_HISTORY"
	if got := d.quoteTable(ep); got != "[custom].[T_HISTORY]" {
		t.Fatalf("unexpected explicit schema: %s", got)
	}
}

func TestSQLServerReadSQLAndBindings(t *testing.T) {
	d := sqlServerDialect{}
	ep := sqlServerEndpoint()
	query, args := d.pageSQL(ep, []string{"ID", "VALUE"}, []string{"ID"}, 25, 50)
	want := "SELECT [ID], [VALUE] FROM [dbo].[T_HISTORY] ORDER BY [ID] OFFSET @p1 ROWS FETCH NEXT @p2 ROWS ONLY"
	if query != want || !reflect.DeepEqual(args, []any{int64(50), 25}) {
		t.Fatalf("unexpected page query: %s %#v", query, args)
	}

	query, args = d.keysetSQL(ep, []string{"ID"}, "ID", "previous", 25)
	want = "SELECT [ID] FROM [dbo].[T_HISTORY] WHERE [ID] > @p1 ORDER BY [ID] OFFSET 0 ROWS FETCH NEXT @p2 ROWS ONLY"
	if query != want || !reflect.DeepEqual(args, []any{"previous", 25}) {
		t.Fatalf("unexpected keyset query: %s %#v", query, args)
	}

	query, args = d.keysetSQL(ep, []string{"ID"}, "ID", nil, 25)
	if strings.Contains(query, "WHERE") || !reflect.DeepEqual(args, []any{25}) {
		t.Fatalf("unexpected initial keyset query: %s %#v", query, args)
	}

	query, args = d.countAfterSQL(ep, "UPDATED_AT", "2026-11-26T00:00:00Z")
	want = "SELECT COUNT(*) FROM [dbo].[T_HISTORY] WHERE [UPDATED_AT] > @p1"
	if query != want || !reflect.DeepEqual(args, []any{"2026-11-26T00:00:00Z"}) {
		t.Fatalf("unexpected count query: %s %#v", query, args)
	}
}

func TestSQLServerWriteSQL(t *testing.T) {
	d := sqlServerDialect{}
	ep := sqlServerEndpoint()
	if got := d.insertSQL(ep, []string{"ID", "VALUE"}, 2); got != "INSERT INTO [dbo].[T_HISTORY] ([ID], [VALUE]) VALUES (@p1,@p2),(@p3,@p4)" {
		t.Fatalf("unexpected insert SQL: %s", got)
	}

	got := d.upsertSQL(ep, []string{"ID", "VALUE"}, []string{"ID"}, 1)
	for _, fragment := range []string{
		"MERGE INTO [dbo].[T_HISTORY] AS TGT USING (VALUES (@p1,@p2)) AS SRC ([ID], [VALUE])",
		"ON (TGT.[ID] = SRC.[ID])",
		"WHEN MATCHED THEN UPDATE SET TGT.[VALUE] = SRC.[VALUE]",
		"WHEN NOT MATCHED THEN INSERT ([ID], [VALUE]) VALUES (SRC.[ID], SRC.[VALUE])",
	} {
		if !strings.Contains(got, fragment) {
			t.Fatalf("upsert SQL missing %q: %s", fragment, got)
		}
	}

	deleteSQL, insertSQL := d.upsertFallbackSQL(ep, []string{"ID"}, []string{"ID"})
	if deleteSQL != "DELETE FROM [dbo].[T_HISTORY] WHERE [ID] = @p1" {
		t.Fatalf("unexpected fallback delete: %s", deleteSQL)
	}
	if insertSQL != "INSERT INTO [dbo].[T_HISTORY] ([ID]) VALUES (@p1)" {
		t.Fatalf("unexpected fallback insert: %s", insertSQL)
	}
}

func TestSQLServerMetadataAndBatchLimit(t *testing.T) {
	d := sqlServerDialect{}
	ep := sqlServerEndpoint()
	ep.Table = "custom.T_HISTORY"
	query, args := d.columnMetaSQL(ep)
	if !strings.Contains(query, "FROM sys.columns") || !reflect.DeepEqual(args, []any{"custom", "T_HISTORY"}) {
		t.Fatalf("unexpected column metadata: %s %#v", query, args)
	}
	query, args = d.primaryKeyMetaSQL(ep)
	if !strings.Contains(query, "CONSTRAINT_TYPE = 'PRIMARY KEY'") || !reflect.DeepEqual(args, []any{"custom", "T_HISTORY"}) {
		t.Fatalf("unexpected primary-key metadata: %s %#v", query, args)
	}
	if got := d.maxRowPerStatement(3); got != 666 || got*3 > 2000 {
		t.Fatalf("unexpected row limit for 3 columns: %d", got)
	}
	if got := d.maxRowPerStatement(2001); got != 1 {
		t.Fatalf("row limit must never be zero: %d", got)
	}
	if d.maxRowPerStatement(3)*3 > 2000 {
		t.Fatal("batch exceeds SQL Server parameter safety margin")
	}
}

func TestSQLServerColumnKinds(t *testing.T) {
	cases := map[string]ValueKind{
		"DATE":             KindTime,
		"DATETIME2":        KindTime,
		"DATETIMEOFFSET":   KindTime,
		"TIME":             KindTime,
		"BIT":              KindNumber,
		"BIGINT":           KindNumber,
		"DECIMAL":          KindNumber,
		"MONEY":            KindNumber,
		"NVARCHAR":         KindText,
		"UNIQUEIDENTIFIER": KindText,
	}
	for typ, want := range cases {
		if got := kindOf(TypeSQLServer, strings.ToLower(typ)); got != want {
			t.Errorf("kindOf(%s) = %s, want %s", typ, got, want)
		}
	}
}
