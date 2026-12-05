import { useEffect, useState } from 'react';
import { fetchBlob } from '../api';

// An image only logged-in people may see: <img src> can't send the token, so it is fetched and shown as a blob
export default function AuthImage({ src, alt, className }: { src: string; alt: string; className?: string }) {
    const [url, setUrl] = useState<string | null>(null);
    useEffect(() => {
        let current = true;
        let made: string | null = null;
        fetchBlob(src)
            .then((blob) => {
                if (!current) return;
                made = URL.createObjectURL(blob);
                setUrl(made);
            })
            .catch(() => {});
        return () => {
            current = false;
            if (made) URL.revokeObjectURL(made);
        };
    }, [src]);
    return url ? <img src={url} alt={alt} className={className} /> : <div className={`${className ?? ''} bg-hover`} aria-hidden />;
}
