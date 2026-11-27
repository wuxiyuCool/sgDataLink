const mockConnect = jest.fn();
const mockRequestQuery = jest.fn();
const mockClose = jest.fn();
const mockConnectionPool = jest.fn(function connectionPool() {
  this.connect = mockConnect;
  this.close = mockClose;
  this.request = () => ({ query: mockRequestQuery });
});

jest.mock('mssql', () => ({ ConnectionPool: mockConnectionPool }));

const sqlServer = require('../../../src/db/sqlServer');

const datasource = {
  id: 'ds-sqlserver',
  host: '127.0.0.1',
  port: 1433,
  database: 'History',
  username: 'sa',
  password: 'secret',
};

describe('SQL Server 连接池', () => {
  beforeEach(async () => {
    await sqlServer.closeSqlServerPools();
    jest.clearAllMocks();
    mockConnect.mockImplementation(function connect() {
      return Promise.resolve(this);
    });
    mockRequestQuery.mockResolvedValue({ recordset: [{ serverTime: new Date() }] });
  });

  afterAll(() => sqlServer.closeSqlServerPools());

  it('连接配置使用 SQL Server 默认端口并复用同一端点的池', async () => {
    const first = await sqlServer.acquireSqlServerPool(datasource);
    const second = await sqlServer.acquireSqlServerPool(datasource);
    expect(second).toBe(first);
    expect(mockConnectionPool).toHaveBeenCalledTimes(1);
    expect(mockConnectionPool).toHaveBeenCalledWith(
      expect.objectContaining({
        server: '127.0.0.1',
        port: 1433,
        user: 'sa',
        password: 'secret',
        database: 'History',
        connectionTimeout: 10000,
        requestTimeout: 10000,
        options: expect.objectContaining({ encrypt: false, trustServerCertificate: true }),
      })
    );
  });

  it('连通测试执行真实 SELECT GETDATE()', async () => {
    await expect(sqlServer.probeSqlServerConnection(datasource)).resolves.toMatchObject({ success: true });
    expect(mockRequestQuery).toHaveBeenCalledWith('SELECT GETDATE() AS serverTime');
  });

  it('建连失败会移除缓存，下一次可以重新尝试', async () => {
    mockConnect.mockRejectedValueOnce(new Error('login failed'));
    await expect(sqlServer.acquireSqlServerPool(datasource)).rejects.toThrow('login failed');
    await expect(sqlServer.acquireSqlServerPool(datasource)).resolves.toBeDefined();
    expect(mockConnectionPool).toHaveBeenCalledTimes(2);
  });
});
