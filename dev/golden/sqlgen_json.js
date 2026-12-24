// run with NODE_PATH=<node app>/node_modules node dev/golden/sqlgen_json.js > internal/sqlfeed/testdata/sequelize_sql.json
const Sequelize = require('sequelize');
const out = {};
for (const dialect of ['mysql', 'postgres', 'mssql']) {
  const sequelize = new Sequelize({ host: 'x', port: 1, username: 'u', password: 'p', database: 'grafana', dialect, logging: false });
  const Metric = sequelize.define('metric', {
    id: { type: Sequelize.INTEGER, primaryKey: true, autoIncrement: true },
    createdAt: Sequelize.DATE, source: Sequelize.STRING, hostname: Sequelize.STRING,
    datacenter: Sequelize.STRING, measurement: Sequelize.STRING, value: Sequelize.FLOAT
  }, { timestamps: false, tableName: 'grafana_metric' });
  const qi = sequelize.getQueryInterface(), qg = qi.queryGenerator;
  const attrs = qg.attributesToSQL(Metric.rawAttributes, { table: 'grafana_metric', context: 'createTable' });
  const ins = qg.insertQuery('grafana_metric', { createdAt: new Date(0), source: 's', hostname: 'h', datacenter: 'd', measurement: 'm', value: 1 }, Metric.rawAttributes, {});
  out[dialect] = { drop: qg.dropTableQuery('grafana_metric', { force: true }), create: qg.createTableQuery('grafana_metric', attrs, { engine: 'InnoDB', charset: null }), insert: ins.query };
}
console.log(JSON.stringify(out, null, 2));
