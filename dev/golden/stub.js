// Recording HTTP stub: node stub.js <port> <outfile>. Replies 200 {} to everything, logs method/url/body as JSONL.
const http = require('http'), fs = require('fs');
const [port, out] = [process.argv[2], process.argv[3]];
fs.writeFileSync(out, '');
http.createServer((req, res) => {
  let b = '';
  req.on('data', d => b += d);
  req.on('end', () => {
    let body = null; try { body = b ? JSON.parse(b) : null; } catch (e) { body = { _raw: b }; }
    fs.appendFileSync(out, JSON.stringify({ method: req.method, url: req.url, headers: { ct: req.headers['content-type'], auth: req.headers.authorization }, body }) + '\n');
    res.writeHead(200, { 'content-type': 'application/json' }); res.end('{}');
  });
}).listen(port, '127.0.0.1');
