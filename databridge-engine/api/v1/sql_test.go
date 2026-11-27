package v1

import (
	"strings"
	"testing"
)

func mysqlEndpoint() EndpointDTO {
	return EndpointDTO{ID: "ds-1", Type: "mysql", Host: "10.45.34.222", Port: 3306, Database: "dataLink", Username: "root", Password: "x"}
}

func TestSQLQueryValidate(t *testing.T) {
	cases := []struct {
		name    string
		sql     string
		wantErr string
	}{
		{"普通 SELECT", "SELECT 1 FROM t", ""},
		{"大小写混排", "select id from t limit 10", ""},
		{"尾部分号允许", "SELECT 1;", ""},
		{"多语句拒绝", "SELECT 1; DROP TABLE t", "多语句"},
		{"DROP 拒绝", "DROP TABLE t", "仅允许 SELECT"},
		{"UPDATE 拒绝", "UPDATE t SET a=1", "仅允许 SELECT"},
		{"INSERT 拒绝（query 侧）", "INSERT INTO t VALUES(1)", "仅允许 SELECT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &SQLQueryRequest{Endpoint: mysqlEndpoint(), SQL: c.sql}
			err := req.Validate()
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if req.Limit != sqlDefaultQueryLimit || req.TimeoutSec != sqlDefaultTimeoutSec {
					t.Fatalf("defaults not applied: limit=%d timeout=%d", req.Limit, req.TimeoutSec)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("want error containing %q, got %v", c.wantErr, err)
			}
		})
	}
}

func TestSQLExecValidate(t *testing.T) {
	cases := []struct {
		name       string
		statements []string
		allowDrop  bool
		wantErr    string
	}{
		{"建表+清空+插入允许", []string{"CREATE TABLE IF NOT EXISTS t (id INT)", "TRUNCATE TABLE t", "INSERT INTO t (id) SELECT 1"}, false, ""},
		{"ALTER ADD COLUMN 允许", []string{"ALTER TABLE t ADD COLUMN c1 VARCHAR(8)"}, false, ""},
		{"ALTER DROP 拒绝", []string{"ALTER TABLE t DROP COLUMN c1"}, false, "白名单"},
		{"DELETE 拒绝", []string{"DELETE FROM t"}, false, "白名单"},
		{"UPDATE 拒绝", []string{"UPDATE t SET a=1"}, false, "白名单"},
		{"DROP 未开 allowDrop 拒绝", []string{"DROP TABLE t"}, false, "allowDrop"},
		{"DROP TABLE 单表允许（v1.13）", []string{"DROP TABLE t"}, true, ""},
		{"DROP TABLE IF EXISTS 反引号允许", []string{"DROP TABLE IF EXISTS `mdl_dwd_demo`"}, true, ""},
		{"DROP TABLE IF EXISTS 方括号与 schema 允许", []string{"DROP TABLE IF EXISTS [dbo].[run_sqlserver_demo]"}, true, ""},
		{"DROP TABLE 转义方括号表名允许", []string{"DROP TABLE [dbo].[run_sqlserver]]demo]"}, true, ""},
		{"DROP TABLE 多表拒绝", []string{"DROP TABLE a, b"}, true, "白名单"},
		{"DROP TABLE CASCADE 尾巴拒绝", []string{"DROP TABLE t CASCADE CONSTRAINTS"}, true, "白名单"},
		{"DROP TABLE PURGE 拒绝", []string{"DROP TABLE t PURGE"}, true, "白名单"},
		{"DROP TABLE 无表名拒绝", []string{"DROP TABLE"}, true, "白名单"},
		{"DROP USER 拒绝", []string{"DROP USER scott"}, true, "白名单"},
		{"MERGE INTO 允许（v1.15 Oracle 幂等刷新）", []string{"MERGE INTO t s USING (SELECT 1 AS id) d ON (s.id = d.id) WHEN MATCHED THEN UPDATE SET s.a = d.a WHEN NOT MATCHED THEN INSERT (id, a) VALUES (d.id, d.a)"}, false, ""},
		{"MERGE INTO 带 DELETE 分支拒绝", []string{"MERGE INTO t s USING (SELECT 1 AS id) d ON (s.id = d.id) WHEN MATCHED THEN UPDATE SET s.a = d.a DELETE WHERE s.a IS NULL"}, false, "DELETE 分支"},
		{"MERGE 缺 INTO 拒绝", []string{"MERGE t s USING x"}, false, "白名单"},
		{"COMMENT ON 允许（v1.15 Oracle 建表注释）", []string{"CREATE TABLE t (a INT)", "COMMENT ON TABLE t IS 'ADS | domain=d'", "COMMENT ON COLUMN t.a IS '数量'"}, false, ""},
		{"COMMENT 缺 ON 拒绝", []string{"COMMENT TABLE t IS 'x'"}, false, "白名单"},
		{"分号拼接拒绝", []string{"SELECT 1; SELECT 2"}, false, "多语句"},
		{"空语句拒绝", []string{"  "}, false, "不能为空"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &SQLExecRequest{InstanceID: "mtr-1", Endpoint: mysqlEndpoint(), Statements: c.statements, AllowDrop: c.allowDrop}
			err := req.Validate()
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("want error containing %q, got %v", c.wantErr, err)
			}
		})
	}
}

func TestSQLServerEndpointGuard(t *testing.T) {
	ep := EndpointDTO{ID: "ds-sqlserver", Type: "sqlserver", Host: "127.0.0.1", Port: 1433, Database: "History", Username: "sa", Password: "x"}
	query := &SQLQueryRequest{Endpoint: ep, SQL: "SELECT TOP 10 * FROM dbo.T_HISTORY"}
	if err := query.Validate(); err != nil {
		t.Fatalf("sqlserver query endpoint must be accepted: %v", err)
	}
	exec := &SQLExecRequest{InstanceID: "mtr-sqlserver", Endpoint: ep, Statements: []string{"MERGE INTO dbo.T_HISTORY T USING (SELECT 1 AS ID) S ON (T.ID = S.ID) WHEN MATCHED THEN UPDATE SET T.ID = S.ID WHEN NOT MATCHED THEN INSERT (ID) VALUES (S.ID)"}}
	if err := exec.Validate(); err != nil {
		t.Fatalf("sqlserver MERGE endpoint must be accepted: %v", err)
	}
	query.Endpoint.Database = ""
	if err := query.Validate(); err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("sqlserver database must be required, got %v", err)
	}
}

func TestSQLEndpointGuard(t *testing.T) {
	ep := mysqlEndpoint()
	ep.Type = "postgresql"
	req := &SQLQueryRequest{Endpoint: ep, SQL: "SELECT 1"}
	if err := req.Validate(); err == nil || !strings.Contains(err.Error(), "仅支持 mysql / oracle / sqlserver") {
		t.Fatalf("postgresql must be rejected, got %v", err)
	}
}
