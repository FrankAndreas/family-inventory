export type NotePart = { text: string } | { href: string };

// Only http(s) addresses; what ends a sentence right after one (. , ; : )) is not part of it
const URL_PATTERN = /https?:\/\/[^\s<>"]+/gi;
const TRAILING = /[.,;:)]+$/;

// A note as text and links. The parts are rendered as React text and <a href>, never as HTML, and nothing but http(s)
// becomes a link (javascript: stays text)
export function toParts(text: string): NotePart[] {
    const parts: NotePart[] = [];
    let last = 0;
    for (const match of text.matchAll(URL_PATTERN)) {
        const href = match[0].replace(TRAILING, '');
        if (/^https?:\/\/./i.test(href)) {
            if (match.index > last) parts.push({ text: text.slice(last, match.index) });
            parts.push({ href });
            last = match.index + href.length;
        }
    }
    if (last < text.length) parts.push({ text: text.slice(last) });
    return parts;
}
