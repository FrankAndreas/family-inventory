import { describe, expect, it } from 'vitest';
import { toParts } from './notes';

describe('toParts', () => {
    it('makes http(s) addresses links, without the punctuation that ends the sentence', () => {
        expect(toParts('Filter XY-12, https://www.galaxus.ch/de/s1/product/123.')).toEqual([
            { text: 'Filter XY-12, ' },
            { href: 'https://www.galaxus.ch/de/s1/product/123' },
            { text: '.' },
        ]);
    });

    it('leaves javascript: and HTML as plain text', () => {
        expect(toParts('javascript:alert(1) <b>x</b>')).toEqual([{ text: 'javascript:alert(1) <b>x</b>' }]);
    });

    it('handles several links, a closing bracket and empty text', () => {
        expect(toParts('(see http://a.ch/x) and https://b.ch;')).toEqual([
            { text: '(see ' },
            { href: 'http://a.ch/x' },
            { text: ') and ' },
            { href: 'https://b.ch' },
            { text: ';' },
        ]);
        expect(toParts('')).toEqual([]);
    });
});
