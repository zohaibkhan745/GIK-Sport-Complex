import { useMemo, useState } from "react";
import { ChevronLeft, ChevronRight, ImageOff, Play, Trophy } from "lucide-react";
import { classifyMedia } from "../utils/media";

interface MediaCarouselProps {
  urls: string[];
  title: string;
}

/** Shows one photo / video at a time with previous / next controls. */
export function MediaCarousel({ urls, title }: MediaCarouselProps) {
  const items = useMemo(() => urls.map(classifyMedia), [urls]);
  const [index, setIndex] = useState(0);
  const [failed, setFailed] = useState<Record<number, boolean>>({});

  if (items.length === 0) {
    return (
      <div className="flex aspect-[16/10] items-center justify-center bg-[var(--color-maroon)]">
        <Trophy className="h-14 w-14 text-[var(--color-gold)]" aria-hidden="true" />
      </div>
    );
  }

  const current = items[index];
  const hasMany = items.length > 1;
  const goPrev = () => setIndex((i) => (i - 1 + items.length) % items.length);
  const goNext = () => setIndex((i) => (i + 1) % items.length);

  return (
    <div
      className="relative aspect-[16/10] overflow-hidden bg-[var(--color-navy)]"
      role="group"
      aria-roledescription="carousel"
      aria-label={`Media for ${title}`}
    >
      {current.kind === "image" &&
        (failed[index] ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 text-[var(--color-gold-light)]">
            <ImageOff className="h-10 w-10" aria-hidden="true" />
            <span className="text-sm">Image unavailable</span>
          </div>
        ) : (
          <img
            key={index}
            src={current.url}
            alt={`${title} (${index + 1} of ${items.length})`}
            loading="lazy"
            className="h-full w-full object-cover"
            onError={() => setFailed((f) => ({ ...f, [index]: true }))}
          />
        ))}

      {current.kind === "video" && (
        <video
          key={index}
          src={current.url}
          controls
          playsInline
          preload="metadata"
          className="h-full w-full bg-black object-contain"
        >
          Your browser can't play this video.
        </video>
      )}

      {current.kind === "youtube" && (
        <iframe
          key={index}
          src={`https://www.youtube-nocookie.com/embed/${current.youtubeId}`}
          title={`${title} video`}
          loading="lazy"
          allow="accelerometer; encrypted-media; gyroscope; picture-in-picture"
          allowFullScreen
          referrerPolicy="strict-origin-when-cross-origin"
          className="h-full w-full border-0 bg-black"
        />
      )}

      {hasMany && (
        <>
          <button
            type="button"
            onClick={goPrev}
            aria-label="Previous photo or video"
            className="absolute left-2 top-1/2 flex h-10 w-10 -translate-y-1/2 items-center justify-center rounded-full bg-white/90 text-[var(--color-navy)] shadow transition hover:bg-white cursor-pointer"
          >
            <ChevronLeft className="h-5 w-5" aria-hidden="true" />
          </button>
          <button
            type="button"
            onClick={goNext}
            aria-label="Next photo or video"
            className="absolute right-2 top-1/2 flex h-10 w-10 -translate-y-1/2 items-center justify-center rounded-full bg-white/90 text-[var(--color-navy)] shadow transition hover:bg-white cursor-pointer"
          >
            <ChevronRight className="h-5 w-5" aria-hidden="true" />
          </button>
          <span
            className="absolute right-2 top-2 rounded-full bg-[var(--color-navy)]/80 px-2.5 py-0.5 text-sm font-semibold text-white"
            aria-live="polite"
          >
            {index + 1} / {items.length}
          </span>
        </>
      )}
    </div>
  );
}

interface MediaThumbProps {
  url: string;
  index: number;
}

/** Small preview used in the draft editor's attachment grid. */
export function MediaThumb({ url, index }: MediaThumbProps) {
  const item = useMemo(() => classifyMedia(url), [url]);
  const [broken, setBroken] = useState(false);

  if (broken) {
    return (
      <div className="flex h-full w-full items-center justify-center bg-neutral-200 text-xs text-neutral-500">
        Can't preview
      </div>
    );
  }

  if (item.kind === "video") {
    return (
      <>
        <video
          src={item.url}
          muted
          preload="metadata"
          className="h-full w-full object-cover"
          onError={() => setBroken(true)}
        />
        <span className="absolute inset-0 flex items-center justify-center bg-black/25">
          <Play className="h-6 w-6 text-white" aria-hidden="true" />
        </span>
      </>
    );
  }

  if (item.kind === "youtube") {
    return (
      <>
        <img
          src={`https://i.ytimg.com/vi/${item.youtubeId}/hqdefault.jpg`}
          alt={`YouTube video ${index + 1}`}
          className="h-full w-full object-cover"
          onError={() => setBroken(true)}
        />
        <span className="absolute inset-0 flex items-center justify-center bg-black/25">
          <Play className="h-6 w-6 text-white" aria-hidden="true" />
        </span>
      </>
    );
  }

  return (
    <img
      src={item.url}
      alt={`Attached preview ${index + 1}`}
      className="h-full w-full object-cover"
      onError={() => setBroken(true)}
    />
  );
}
