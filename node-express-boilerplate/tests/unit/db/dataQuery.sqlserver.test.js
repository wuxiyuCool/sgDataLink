process.env.NODE_ENV = 'test';
process.env.DB_DRIVER = 'memory';
process.env.MEM_MOCK = 'true';

jest.mock('../../../src/db/sqlServer', () => ({
  acquireSqlServerPool: jest.fn(),
  closeSqlServerPools: jest.fn(),
}));

const sqlServer = require('../../../src/db/sqlServer');
const dataQuery = require('../../../src/db/dataQuery');

const datasource = {
  id: 'ds-sqlserver',
  type: 'sqlserver',
  host: '127.0.0.1',
  port: 1433,
  database: 'History',
  username: 'sa',
  password: 'secret',
};

const makeRequest = () => {
  const request = { query: jest.fn(), input: jest.fn() };
  request.input.mockReturnValue(request);
  return request;
};

const usePool = (results) => {
  const requests = [];
  const pool = {
    request: jest.fn(() => {
      const request = makeRequest();
      request.query.mockResolvedValue(results[requests.length]);
      requests.push(request);
      return request;
    }),
  };
  sqlServer.acquireSqlServerPool.mockResolvedValue(pool);
  return requests;
};

describe('SQL Server 数据查询', () => {
  beforeEach(() => jest.clearAllMocks());

  it('named/list 参数按出现顺序转换为 @p 绑定，值不进入 SQL', () => {
    const bound = dataQuery.prepareBindings('SELECT * FROM T WHERE ID IN (:ids) AND UPDATED_AT >= :since', [
      { name: 'ids', value: [3, 5] },
      { name: 'since', value: '2026-11-26T00:00:00Z' },
    ]);
    expect(bound.sqlServerSql).toBe('SELECT * FROM T WHERE ID IN (@p1, @p2) AND UPDATED_AT >= @p3');
    expect(bound.sqlServerValues).toEqual([3, 5, '2026-11-26T00:00:00Z']);
  });

  it('表查询使用方括号标识符、绑定过滤值与 OFFSET/FETCH 分页', async () => {
    const requests = usePool([{ recordset: [{ total: 7 }] }, { recordset: [{ ID: 7, VALUE: 70 }] }]);
    const result = await dataQuery.query(datasource, {
      tableName: 'dbo.T_HISTORY',
      fields: [{ name: 'ID' }, { name: 'VALUE' }],
      filters: [{ column: 'ID', value: 7 }],
      page: 2,
      size: 10,
    });
    expect(requests[0].query.mock.calls[0][0]).toBe('SELECT COUNT(*) AS total FROM [dbo].[T_HISTORY] WHERE [ID] = @f0');
    expect(requests[1].query.mock.calls[0][0]).toContain('OFFSET @offset ROWS FETCH NEXT @size ROWS ONLY');
    expect(requests[1].input.mock.calls).toEqual([
      ['f0', 7],
      ['offset', 10],
      ['size', 10],
    ]);
    expect(result).toEqual({ fields: ['ID', 'VALUE'], rows: [[7, 70]], total: 7 });
  });

  it('自定义 SQL 分页保留参数顺序，空结果仍从列元数据返回 fields', async () => {
    const emptyRows = [];
    emptyRows.columns = { ID: { name: 'ID' }, VALUE: { name: 'VALUE' } };
    const requests = usePool([{ recordset: [{ total: 0 }] }, { recordset: emptyRows }]);
    const result = await dataQuery.queryCustom(datasource, {
      sql: 'SELECT ID, VALUE FROM dbo.T_HISTORY WHERE ID > :minId',
      params: [{ name: 'minId', value: 10 }],
      page: 2,
      size: 20,
    });
    expect(requests[0].query.mock.calls[0][0]).toBe(
      'SELECT COUNT(*) AS total FROM (SELECT ID, VALUE FROM dbo.T_HISTORY WHERE ID > @p1) dbr_cnt'
    );
    expect(requests[1].query.mock.calls[0][0]).toContain('OFFSET @p2 ROWS FETCH NEXT @p3 ROWS ONLY');
    expect(requests[1].input.mock.calls).toEqual([
      ['p1', 10],
      ['p2', 20],
      ['p3', 20],
    ]);
    expect(result).toMatchObject({ fields: ['ID', 'VALUE'], rows: [], total: 0, page: 2, size: 20 });
  });

  it('元数据查询返回 schema.table、字段类型与注释', async () => {
    const requests = usePool([
      { recordset: [{ name: 'dbo.T_HISTORY', comment: 'VIEW' }] },
      {
        recordset: [
          { name: 'ID', dataType: 'BIGINT', nullable: 'NO', comment: null },
          { name: 'VALUE', dataType: 'DECIMAL', numPrecision: 18, numScale: 2, nullable: 'YES', comment: '数值' },
        ],
      },
    ]);
    await expect(dataQuery.listTables(datasource, 'HISTORY%')).resolves.toEqual([
      { name: 'dbo.T_HISTORY', comment: 'VIEW' },
    ]);
    expect(requests[0].input).toHaveBeenCalledWith('keyword', '%HISTORY\\%%');
    await expect(dataQuery.listColumns(datasource, 'dbo.T_HISTORY')).resolves.toEqual([
      { name: 'ID', type: 'BIGINT', nullable: false, comment: null },
      { name: 'VALUE', type: 'DECIMAL(18,2)', nullable: true, comment: '数值' },
    ]);
    expect(requests[1].input.mock.calls).toEqual([
      ['schema', 'dbo'],
      ['tableName', 'T_HISTORY'],
    ]);
  });

  it('拒绝不合法的表名与字段名', async () => {
    await expect(dataQuery.listColumns(datasource, 'dbo.T; DROP TABLE X')).rejects.toThrow('表名');
    await expect(
      dataQuery.query(datasource, { tableName: 'T', fields: [{ name: 'ID]; DROP TABLE X;--' }] })
    ).rejects.toThrow('字段名');
  });
});
