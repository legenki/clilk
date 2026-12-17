// Stand-in for backend/server.ts (which needs a Gemini key): same port, same
// bind address and the same /api/usage response shape.
import http from 'node:http';

const tokenStats = { inputTokens: 1200, outputTokens: 800, totalTokens: 2000, requests: 3 };
const PORT = process.env.PORT || 3001;
http.createServer((req, res) => {
  if (req.url === '/api/usage') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(tokenStats));
    return;
  }
  res.writeHead(404).end();
}).listen(Number(PORT), '0.0.0.0', () => {
  console.log(`Proxy server running on http://localhost:${PORT}`);
});
