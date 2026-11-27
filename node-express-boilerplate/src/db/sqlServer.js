const crypto = require('crypto');

const QUERY_TIMEOUT_MS = 10000;
const pools = new Map();

const poolKeyOf = (ds) =>
  `${ds.id || ds.host}|${crypto
    .createHash('sha1')
    .update(`${ds.username}:${ds.password}@${ds.host}:${ds.port}/${ds.database}`)
    .digest('hex')}`;

const acquireSqlServerPool = (ds) => {
  const key = poolKeyOf(ds);
  let pooled = pools.get(key);
  if (!pooled) {
    // Jest 26 无法解析 mssql 对 node: 内置模块的引用，按需加载避免无关测试装载驱动。
    // eslint-disable-next-line global-require
    const { ConnectionPool } = require('mssql');
    const created = new ConnectionPool({
      server: String(ds.host || ''),
      port: Number(ds.port) || 1433,
      user: String(ds.username || ''),
      password: ds.password === undefined || ds.password === null ? '' : String(ds.password),
      database: String(ds.database || ''),
      appName: 'DataBridge',
      connectionTimeout: QUERY_TIMEOUT_MS,
      requestTimeout: QUERY_TIMEOUT_MS,
      pool: { min: 0, max: 10, idleTimeout: 30000 },
      options: { encrypt: false, trustServerCertificate: true, enableArithAbort: true },
    })
      .connect()
      .catch((err) => {
        pools.delete(key);
        throw err;
      });
    pooled = created;
    pools.set(key, pooled);
  }
  return pooled;
};

const closeSqlServerPools = async () => {
  const entries = Array.from(pools.values());
  pools.clear();
  await Promise.allSettled(entries.map(async (pool) => (await pool).close()));
};

const probeSqlServerConnection = async (connConfig = {}) => {
  const started = Date.now();
  const port = Number(connConfig.port) || 1433;
  try {
    const pool = await acquireSqlServerPool(connConfig);
    await pool.request().query('SELECT GETDATE() AS serverTime');
    return {
      success: true,
      latencyMs: Date.now() - started,
      message: `连接成功: sqlserver://${connConfig.host}:${port}/${connConfig.database || ''}`,
    };
  } catch (err) {
    return {
      success: false,
      latencyMs: Date.now() - started,
      message: `连接失败(${err && err.code ? err.code : 'UNKNOWN_ERROR'}): ${
        err && err.message ? err.message : 'SQL Server 连接失败'
      }`,
    };
  }
};

module.exports = {
  QUERY_TIMEOUT_MS,
  acquireSqlServerPool,
  closeSqlServerPools,
  probeSqlServerConnection,
};
