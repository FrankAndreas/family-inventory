// A stand-in for the family budget in the browser tests and the contract check (scripts/contract-check.sh): the two read
// endpoints of the inventory and the receipt download, from fixed invented data. Any Bearer token is accepted (the
// budget's own rules are tested in the budget). PORT: another port than 8141.
import http from 'node:http';

const PORT = Number(process.env.PORT ?? 8141);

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

// A picture as a receipt: 8×6 pixels of one colour
const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAIAAABxZ0isAAAAFUlEQVR42mP88OEZAzbAxIAD0EMCAJ6rAtLs7uBKAAAAAElFTkSuQmCC', 'base64');

// For the contract check: a booking that bought an investment, with receipts of every sort, and one with a receipt that is
// no picture; a person's investment, and a common one whose booking the person may not see
const TRANSACTIONS = {
    't-velo': TRANSACTION,
    't-kueche': {
        ...TRANSACTION, id: 't-kueche', date: '2026-06-11T09:30:00', text: 'Küchen Beispiel GmbH', amount_cents: 129000,
        member_hub_id: 3, asset_id: 'v-kuehlschrank',
        items: [
            { id: 'i-kuehlschrank', name: 'Kühlschrank', amount_cents: 119000, person_hub_id: 3 },
            { id: 'i-lieferung', name: 'Lieferung', amount_cents: 10000, person_hub_id: 999 },
        ],
        attachments: [
            { id: 'a-foto', filename: 'kassenzettel.png', content_type: 'image/png' },
            { id: 'a-mail', filename: 'bestellung.eml', content_type: 'message/rfc822' },
            { id: 'a-beleg', filename: 'rechnung küche.pdf', content_type: 'application/pdf' },
        ],
    },
    't-unlesbar': {
        ...TRANSACTION, id: 't-unlesbar',
        attachments: [...TRANSACTION.attachments, { id: 'a-unlesbar', filename: 'foto.jpg', content_type: 'image/jpeg' }],
    },
};
const ASSETS = {
    'v-kuehlschrank': {
        id: 'v-kuehlschrank', name: 'Kühlschrank', price_cents: 119000, purchase_date: '2026-06-11', owner_hub_id: 3,
        common: false, purchase_transaction_id: 't-kueche',
    },
    'v-sofa': {
        id: 'v-sofa', name: 'Sofa', price_cents: 210000, purchase_date: null, owner_hub_id: 3, common: true,
        purchase_transaction_id: 't-fremd',
    },
};

function send(response, status, body, type = 'application/json') {
    response.writeHead(status, { 'Content-Type': type });
    response.end(Buffer.isBuffer(body) ? body : JSON.stringify(body));
}

http.createServer((request, response) => {
    const path = new URL(request.url, 'http://localhost').pathname;
    if (path === '/health') return send(response, 200, { status: 'ok' });
    if (!/^Bearer \S+/.test(request.headers.authorization ?? '')) return send(response, 401, { detail: { code: 'not_logged_in' } });
    const [, kind, id] = path.match(/^\/api\/v1\/(.+)\/([^/]+)$/) ?? [];
    if (id === 't-stoerung') return send(response, 500, { detail: { code: 'broken' } });
    if (kind === 'inventory/transactions' && TRANSACTIONS[id]) return send(response, 200, TRANSACTIONS[id]);
    if (kind === 'inventory/assets' && ASSETS[id]) return send(response, 200, ASSETS[id]);
    if (path === '/api/v1/attachments/a-beleg') return send(response, 200, PDF, 'application/pdf');
    if (path === '/api/v1/attachments/a-foto') return send(response, 200, PNG, 'image/png');
    if (path === '/api/v1/attachments/a-unlesbar') return send(response, 200, Buffer.from('kein Bild'), 'image/jpeg');
    send(response, 404, { detail: { code: 'not_found' } });
}).listen(PORT);
