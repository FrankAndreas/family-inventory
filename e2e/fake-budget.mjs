// A stand-in for the family budget in the browser tests: the two read endpoints of the inventory and the receipt
// download, from fixed invented data. Any Bearer token is accepted (the budget's own rules are tested in the budget).
import http from 'node:http';

const PORT = 8141;

// A one-page PDF with invented content
const PDF = Buffer.from('%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n'
    + '3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R/Size 4>>\n%%EOF\n');

const TRANSACTION = {
    id: 't-velo',
    date: '2026-05-02',
    text: 'Velo Muster AG',
    amount_cents: 32900,
    account_owner_hub_id: null,
    member_hub_id: null,
    asset_id: null,
    items: [
        { id: 'i-velo', name: 'Kinder-Velo', amount_cents: 34900, person_hub_id: null },
        { id: 'i-rabatt', name: 'Rabatt', amount_cents: -2000, person_hub_id: null },
    ],
    attachments: [{ id: 'a-beleg', filename: 'beleg-velo.pdf', content_type: 'application/pdf' }],
};

function send(response, status, body, type = 'application/json') {
    response.writeHead(status, { 'Content-Type': type });
    response.end(Buffer.isBuffer(body) ? body : JSON.stringify(body));
}

http.createServer((request, response) => {
    const path = new URL(request.url, 'http://localhost').pathname;
    if (path === '/health') return send(response, 200, { status: 'ok' });
    if (!/^Bearer \S+/.test(request.headers.authorization ?? '')) return send(response, 401, { detail: { code: 'not_logged_in' } });
    if (path === '/api/v1/inventory/transactions/t-velo') return send(response, 200, TRANSACTION);
    if (path === '/api/v1/attachments/a-beleg') return send(response, 200, PDF, 'application/pdf');
    send(response, 404, { detail: { code: 'not_found' } });
}).listen(PORT);
