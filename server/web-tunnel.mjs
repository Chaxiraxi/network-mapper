import {readFileSync} from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import {pipeline} from 'node:stream';

const [certificate, webPort = '28080', sshPort = '28443'] = process.argv.slice(2);
if (!certificate) throw new Error('Usage: node web-tunnel.mjs localhost.pem [port-web] [port-tunnel]');

const ca = readFileSync(certificate);
const proxyPort = Number(webPort);
const tunnelPort = Number(sshPort);
if (![proxyPort, tunnelPort].every(port => Number.isInteger(port) && port >= 1024 && port <= 65535)) throw new Error("Ports invalides");
const loopbackNames = new Set(['localhost:' + proxyPort, '127.0.0.1:' + proxyPort]);
const hopHeaders = ['connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization',
  'te', 'trailer', 'transfer-encoding', 'upgrade'];

function endToEndHeaders(headers) {
  const result = {...headers};
  const listed = String(result.connection || '').split(',').map(name => name.trim().toLowerCase());
  for (const header of [...hopHeaders, ...listed]) delete result[header];
  return result;
}

const server = http.createServer((request, response) => {
  if (!loopbackNames.has(request.headers.host) || !request.url.startsWith('/') || request.url.startsWith('//')) {
    response.writeHead(400).end();
    return;
  }
  const headers = endToEndHeaders(request.headers);
  headers.host = 'localhost:' + tunnelPort;
  const upstream = https.request({
    host: '127.0.0.1', port: tunnelPort, servername: 'localhost', ca,
    path: request.url, method: request.method, headers,
  }, incoming => {
    if (response.destroyed || response.writableEnded) {
      incoming.resume();
      return;
    }
    const reply = endToEndHeaders(incoming.headers);
    if (reply['set-cookie']) {
      reply['set-cookie'] = reply['set-cookie'].map(cookie => cookie.replace(/;\s*Secure(?=;|$)/gi, ''));
    }
    response.writeHead(incoming.statusCode, reply);
    pipeline(incoming, response, () => {});
  });
  response.on('close', () => {
    if (!response.writableEnded) upstream.destroy();
  });
  upstream.on('error', () => {
    if (response.destroyed || response.writableEnded) return;
    if (!response.headersSent) response.writeHead(502).end('Tunnel HTTPS indisponible');
    else response.destroy();
  });
  pipeline(request, upstream, () => {});
});
server.listen(proxyPort, '127.0.0.1', () => console.log('Démo Web NUC : http://localhost:' + proxyPort + '/'));
