import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { classifyMedia } from "../utils/media";

/**
 * Cleans up a link typed/pasted by the admin.
 * Returns null if it is not a valid http(s) link.
 * Also converts Google Drive "share" links into directly viewable image links.
 */
export function normalizeMediaUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;

  if (parsed.hostname === "drive.google.com") {
    const match = parsed.pathname.match(/\/file\/d\/([^/]+)/);
    if (match) {
      return `https://drive.google.com/uc?export=view&id=${match[1]}`;
    }
  }
  return parsed.toString();
}

function SafeImage({
  src,
  alt,
  className,
}: {
  src: string;
  alt: string;
  className?: string;
}) {
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setFailed(false);
  }, [src]);

  if (failed) {
    return (
      <div className="flex h-full w-full flex-col items-center justify-center gap-2 bg-neutral-100 p-4 text-center">
        <p className="text-sm text-[var(--color-navy-soft)]">
          This image could not be loaded.
        </p>
        <a
          href={src}
          target="_blank"
          rel="noopener noreferrer"
          className="text-sm font-semibold text-[var(--color-maroon)] underline"
        >
          Open link
        </a>
      </div>
    );
  }

  return (
    <img
      src={src}
      alt={alt}
      loading="lazy"
      referrerPolicy="no-referrer"
      onError={() => setFailed(true)}
      className={className}
    />
  );
}

interface MediaGalleryProps {
  urls: string[];
  title: string;
}

export function MediaGallery({ urls, title }: MediaGalleryProps) {
  const items = urls.map((u) => classifyMedia(u));
  const [index, setIndex] = useState(0);
  const [lightbox, setLightbox] = useState<number | null>(null);
  const closeButtonRef = useRef<HTMLButtonElement | null>(null);

  const safeIndex = Math.min(index, Math.max(items.length - 1, 0));
  const current = items[safeIndex];

  // Positions (in `items`) of all images, so the lightbox can step through them
  const imagePositions = items
    .map((it, i) => (it.kind === "image" ? i : -1))
    .filter((i) => i >= 0);

  const closeLightbox = useCallback(() => setLightbox(null), []);

  const stepLightbox = useCallback(
    (direction: 1 | -1) => {
      setLightbox((prev) => {
        if (prev === null || imagePositions.length < 2) return prev;
        const pos = imagePositions.indexOf(prev);
        const next =
          (pos + direction + imagePositions.length) % imagePositions.length;
        return imagePositions[next];
      });
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [imagePositions.join(",")]
  );

  // Keyboard: Esc closes, arrows navigate. Also lock page scroll while open.
  useEffect(() => {
    if (lightbox === null) return;

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") closeLightbox();
      else if (e.key === "ArrowRight") stepLightbox(1);
      else if (e.key === "ArrowLeft") stepLightbox(-1);
    };
    window.addEventListener("keydown", onKeyDown);

    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    closeButtonRef.current?.focus();

    return () => {
      window.removeEventListener("keydown", onKeyDown);
      document.body.style.overflow = previousOverflow;
    };
  }, [lightbox, closeLightbox, stepLightbox]);

  if (items.length === 0 || !current) return null;

  const goPrev = () =>
    setIndex((safeIndex - 1 + items.length) % items.length);
  const goNext = () => setIndex((safeIndex + 1) % items.length);

  return (
    <>
      <div className="relative bg-neutral-100">
        <div className="aspect-video w-full overflow-hidden">
          {current.kind === "youtube" && (
            <iframe
              key={current.url}
              src={`https://www.youtube-nocookie.com/embed/${current.youtubeId}`}
              title={`${title} - video ${safeIndex + 1}`}
              className="h-full w-full"
              allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
              allowFullScreen
            />
          )}

          {current.kind === "video" && (
            <video
              key={current.url}
              src={current.url}
              controls
              preload="metadata"
              className="h-full w-full bg-black object-contain"
            />
          )}

          {current.kind === "image" && (
            <button
              type="button"
              onClick={() => setLightbox(safeIndex)}
              aria-label={`Open photo ${safeIndex + 1} of ${title} in full view`}
              className="block h-full w-full cursor-zoom-in"
            >
              <SafeImage
                src={current.url}
                alt={`${title} - photo ${safeIndex + 1}`}
                className="h-full w-full object-cover"
              />
            </button>
          )}
        </div>

        {items.length > 1 && (
          <>
            <button
              type="button"
              onClick={goPrev}
              aria-label="Previous media"
              className="absolute left-2 top-1/2 -translate-y-1/2 rounded-full bg-black/55 p-1.5 text-white transition hover:bg-black/75 cursor-pointer"
            >
              <ChevronLeft className="h-5 w-5" aria-hidden="true" />
            </button>
            <button
              type="button"
              onClick={goNext}
              aria-label="Next media"
              className="absolute right-2 top-1/2 -translate-y-1/2 rounded-full bg-black/55 p-1.5 text-white transition hover:bg-black/75 cursor-pointer"
            >
              <ChevronRight className="h-5 w-5" aria-hidden="true" />
            </button>
            <span className="absolute bottom-2 right-2 rounded bg-black/60 px-2 py-0.5 text-xs font-medium text-white">
              {safeIndex + 1} / {items.length}
            </span>
          </>
        )}
      </div>

      {/* Full-size image viewer */}
      {lightbox !== null && items[lightbox]?.kind === "image" && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={`${title} - full size photo`}
          className="fixed inset-0 z-[100] flex items-center justify-center bg-black/90 p-4"
          onClick={closeLightbox}
        >
          <button
            ref={closeButtonRef}
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              closeLightbox();
            }}
            aria-label="Close full size photo"
            className="absolute right-4 top-4 flex h-11 w-11 items-center justify-center rounded-full bg-white/15 text-white transition hover:bg-white/30 cursor-pointer"
          >
            <X className="h-6 w-6" aria-hidden="true" />
          </button>

          {imagePositions.length > 1 && (
            <>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  stepLightbox(-1);
                }}
                aria-label="Previous photo"
                className="absolute left-4 top-1/2 -translate-y-1/2 flex h-11 w-11 items-center justify-center rounded-full bg-white/15 text-white transition hover:bg-white/30 cursor-pointer"
              >
                <ChevronLeft className="h-6 w-6" aria-hidden="true" />
              </button>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  stepLightbox(1);
                }}
                aria-label="Next photo"
                className="absolute right-4 top-1/2 -translate-y-1/2 flex h-11 w-11 items-center justify-center rounded-full bg-white/15 text-white transition hover:bg-white/30 cursor-pointer"
              >
                <ChevronRight className="h-6 w-6" aria-hidden="true" />
              </button>
            </>
          )}

          <div
            className="flex max-h-full max-w-full items-center justify-center"
            onClick={(e) => e.stopPropagation()}
          >
            <SafeImage
              src={items[lightbox].url}
              alt={`${title} - photo ${lightbox + 1}`}
              className="max-h-[90vh] max-w-[95vw] rounded-md object-contain shadow-2xl"
            />
          </div>
        </div>
      )}
    </>
  );
}
