package dbio

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	_ "github.com/microsoft/go-mssqldb"
)

type sqlServerDialect struct{}

const sqlServerDriverName = "sqlserver"

func (sqlServerDialect) name() string       { return TypeSQLServer }
func (sqlServerDialect) driverName() string { return sqlServerDriverName }
func (sqlServerDialect) placeholder(n int) string {
	return fmt.Sprintf("@p%d", n)
}

func (sqlServerDialect) quoteIdent(id string) string {
	return "[" + strings.ReplaceAll(id, "]", "]]") + "]"
}

func (d sqlServerDialect) quoteTable(ep Endpoint) string {
	schema, table := splitTable(ep.Table)
	if schema == "" {
		schema = ep.defaultSchema()
	}
	return d.quoteIdent(schema) + "." + d.quoteIdent(table)
}

func (sqlServerDialect) connectString(ep Endpoint) (string, error) {
	if err := ep.ValidateConnect(); err != nil {
		return "", err
	}
	u := url.URL{
		Scheme: "sqlserver",
		User:   url.UserPassword(ep.Username, ep.Password),
		Host:   net.JoinHostPort(strings.TrimSpace(ep.Host), fmt.Sprintf("%d", ep.Port)),
	}
	q := u.Query()
	q.Set("database", strings.TrimSpace(ep.Database))
	q.Set("encrypt", "disable")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (d sqlServerDialect) countSQL(ep Endpoint) string {
	return "SELECT COUNT(*) FROM " + d.quoteTable(ep)
}

func (d sqlServerDialect) probeSQL(ep Endpoint, cols []string) string {
	return "SELECT TOP 0 " + joinQuoted(d, cols) + " FROM " + d.quoteTable(ep)
}

func (d sqlServerDialect) countAfterSQL(ep Endpoint, col string, after any) (string, []any) {
	if after == nil {
		return d.countSQL(ep), nil
	}
	b := newBindArgs(d)
	return "SELECT COUNT(*) FROM " + d.quoteTable(ep) + " WHERE " + d.quoteIdent(col) + " > " + b.push(after), b.args
}

func (d sqlServerDialect) pageSQL(ep Endpoint, cols []string, orderBy []string, limit int, offset int64) (string, []any) {
	b := newBindArgs(d)
	sql := "SELECT " + joinQuoted(d, cols) + " FROM " + d.quoteTable(ep)
	if len(orderBy) > 0 {
		sql += " ORDER BY " + joinQuoted(d, orderBy)
	}
	return sql + " OFFSET " + b.push(offset) + " ROWS FETCH NEXT " + b.push(limit) + " ROWS ONLY", b.args
}

func (d sqlServerDialect) keysetSQL(ep Endpoint, cols []string, col string, after any, limit int) (string, []any) {
	b := newBindArgs(d)
	sql := "SELECT " + joinQuoted(d, cols) + " FROM " + d.quoteTable(ep)
	if after != nil {
		sql += " WHERE " + d.quoteIdent(col) + " > " + b.push(after)
	}
	return sql + " ORDER BY " + d.quoteIdent(col) + " OFFSET 0 ROWS FETCH NEXT " + b.push(limit) + " ROWS ONLY", b.args
}

func (sqlServerDialect) serverTimeSQL() string { return "SELECT GETDATE()" }

func (d sqlServerDialect) columnMetaSQL(ep Endpoint) (string, []any) {
	return `SELECT c.name, t.name
FROM sys.columns c
JOIN sys.objects o ON o.object_id = c.object_id
JOIN sys.types t ON t.user_type_id = c.user_type_id
WHERE SCHEMA_NAME(o.schema_id) = @p1 AND o.name = @p2 AND o.type IN ('U', 'V')
ORDER BY c.column_id`, []any{ep.schemaOf(), ep.tableOnly()}
}

func (d sqlServerDialect) primaryKeyMetaSQL(ep Endpoint) (string, []any) {
	return `SELECT k.COLUMN_NAME
FROM INFORMATION_SCHEMA.TABLE_CONSTRAINTS t
JOIN INFORMATION_SCHEMA.KEY_COLUMN_USAGE k
  ON k.CONSTRAINT_SCHEMA = t.CONSTRAINT_SCHEMA AND k.CONSTRAINT_NAME = t.CONSTRAINT_NAME
WHERE t.CONSTRAINT_TYPE = 'PRIMARY KEY' AND t.TABLE_SCHEMA = @p1 AND t.TABLE_NAME = @p2
ORDER BY k.ORDINAL_POSITION`, []any{ep.schemaOf(), ep.tableOnly()}
}

func (sqlServerDialect) multiRow() bool { return true }

func (sqlServerDialect) maxRowPerStatement(cols int) int {
	if cols <= 0 {
		return 1
	}
	n := 2000 / cols
	if n < 1 {
		n = 1
	}
	return n
}

func (d sqlServerDialect) clearSQL(ep Endpoint) string { return "TRUNCATE TABLE " + d.quoteTable(ep) }

func (d sqlServerDialect) insertSQL(ep Endpoint, cols []string, rows int) string {
	if rows < 1 {
		rows = 1
	}
	groups := make([]string, 0, rows)
	for row := 0; row < rows; row++ {
		holders := make([]string, len(cols))
		for i := range cols {
			holders[i] = d.placeholder(row*len(cols) + i + 1)
		}
		groups = append(groups, "("+strings.Join(holders, ",")+")")
	}
	return "INSERT INTO " + d.quoteTable(ep) + " (" + joinQuoted(d, cols) + ") VALUES " + strings.Join(groups, ",")
}

func (d sqlServerDialect) upsertSQL(ep Endpoint, cols, pkCols []string, rows int) string {
	if rows < 1 {
		rows = 1
	}
	groups := make([]string, 0, rows)
	for row := 0; row < rows; row++ {
		holders := make([]string, len(cols))
		for i := range cols {
			holders[i] = d.placeholder(row*len(cols) + i + 1)
		}
		groups = append(groups, "("+strings.Join(holders, ",")+")")
	}
	on := make([]string, 0, len(pkCols))
	for _, c := range pkCols {
		on = append(on, "TGT."+d.quoteIdent(c)+" = SRC."+d.quoteIdent(c))
	}
	update := make([]string, 0, len(cols))
	for _, c := range cols {
		if !containsFold(pkCols, c) {
			update = append(update, "TGT."+d.quoteIdent(c)+" = SRC."+d.quoteIdent(c))
		}
	}
	if len(update) == 0 && len(pkCols) > 0 {
		update = append(update, "TGT."+d.quoteIdent(pkCols[0])+" = SRC."+d.quoteIdent(pkCols[0]))
	}
	insertVals := make([]string, 0, len(cols))
	for _, c := range cols {
		insertVals = append(insertVals, "SRC."+d.quoteIdent(c))
	}
	return "MERGE INTO " + d.quoteTable(ep) + " AS TGT USING (VALUES " + strings.Join(groups, ",") +
		") AS SRC (" + joinQuoted(d, cols) + ") ON (" + strings.Join(on, " AND ") + ")" +
		" WHEN MATCHED THEN UPDATE SET " + strings.Join(update, ", ") +
		" WHEN NOT MATCHED THEN INSERT (" + joinQuoted(d, cols) + ") VALUES (" + strings.Join(insertVals, ", ") + ")"
}

func (d sqlServerDialect) upsertFallbackSQL(ep Endpoint, cols, pkCols []string) (string, string) {
	where := make([]string, 0, len(pkCols))
	for i, c := range pkCols {
		where = append(where, d.quoteIdent(c)+" = "+d.placeholder(i+1))
	}
	return "DELETE FROM " + d.quoteTable(ep) + " WHERE " + strings.Join(where, " AND "), d.insertSQL(ep, cols, 1)
}
