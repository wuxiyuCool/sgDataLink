process.env.NODE_ENV = 'test';
process.env.DB_DRIVER = 'memory';
process.env.MEM_MOCK = 'true';

jest.mock('../../../src/db/sqlServer', () => ({ probeSqlServerConnection: jest.fn() }));

const config = require('../../../src/config/config');
const sqlServer = require('../../../src/db/sqlServer');
const datasourceService = require('../../../src/services/datasource.service');
const validation = require('../../../src/validations/datasource.validation');

const body = {
  name: 'inSQL 历史库',
  type: 'sqlserver',
  host: '127.0.0.1',
  database: 'History',
  username: 'sa',
  password: 'secret',
};

describe('SQL Server / inSQL 数据源', () => {
  const originalDriver = config.db.driver;

  beforeEach(() => {
    config.db.driver = 'memory';
    jest.clearAllMocks();
  });

  afterAll(() => {
    config.db.driver = originalDriver;
  });

  it('创建时默认端口 1433 且响应密码脱敏', async () => {
    const created = await datasourceService.createDataSource(body);
    expect(created).toMatchObject({ type: 'sqlserver', port: 1433, password: '***' });
  });

  it('Joi 校验接受 sqlserver 类型', () => {
    expect(validation.createDataSource.body.validate({ ...body, port: 1433 }).error).toBeUndefined();
  });

  it('mysql 存储驱动下连通测试分发给 mssql 真实握手', async () => {
    config.db.driver = 'mysql';
    sqlServer.probeSqlServerConnection.mockResolvedValue({ success: true, latencyMs: 1, message: 'ok' });
    await expect(datasourceService.testConnection(body)).resolves.toMatchObject({ success: true });
    expect(sqlServer.probeSqlServerConnection).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'sqlserver', database: 'History' })
    );
  });

  it('memory 存储驱动下仍按既有 mock 规则处理', async () => {
    await expect(datasourceService.testConnection(body)).resolves.toMatchObject({ success: true });
    expect(sqlServer.probeSqlServerConnection).not.toHaveBeenCalled();
  });
});
