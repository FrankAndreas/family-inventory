import { toParts } from '../notes';

// A note's text with its web links; React escapes the text, only http(s) addresses become links
export default function Notes({ text }: { text: string }) {
    return (
        <p className="whitespace-pre-wrap break-words">
            {toParts(text).map((part, i) =>
                'href' in part ? (
                    <a key={i} href={part.href} target="_blank" rel="noopener noreferrer" className="text-accent underline">
                        {part.href}
                    </a>
                ) : (
                    <span key={i}>{part.text}</span>
                ),
            )}
        </p>
    );
}
