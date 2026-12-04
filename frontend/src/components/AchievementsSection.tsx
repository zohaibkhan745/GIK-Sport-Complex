import { useEffect, useState, useCallback, useRef } from "react";
import { Link } from "react-router-dom";
import { Plus, Settings2 } from "lucide-react";
import { api } from "../api";
import { useAuth } from "../context/AuthContext";
import type { PublicContentItem } from "../types";
import { MediaGallery } from "./MediaGallery";
import { DeleteContentButton } from "./DeleteContentButton";

function formatContentDate(isoString: string): string {
  try {
    const d = new Date(isoString);
    if (isNaN(d.getTime())) return isoString;
    return d.toLocaleDateString("en-US", {
      year: "numeric",
      month: "short",
      day: "numeric",
    });
  } catch {
    return isoString;
  }
}

export function AchievementsSection() {
  const { user } = useAuth();
  const canManageContent = Boolean(
    user &&
      (user.roles.includes("sports_director") ||
        user.roles.includes("super_admin"))
  );

  const [items, setItems] = useState<PublicContentItem[]>([]);
  const [isLoading, setIsLoading] = useState<boolean>(true);
  const [error, setError] = useState<string | null>(null);
  const abortControllerRef = useRef<AbortController | null>(null);

  const loadAchievements = useCallback(async () => {
    if (abortControllerRef.current) {
      abortControllerRef.current.abort();
    }
    const controller = new AbortController();
    abortControllerRef.current = controller;

    setIsLoading(true);
    setError(null);

    try {
      const data = await api.getAchievementsFeed({ signal: controller.signal });
      setItems(data);
      setError(null);
    } catch (err: unknown) {
      if (
        (err instanceof DOMException && err.name === "AbortError") ||
        (err instanceof Error && err.name === "AbortError")
      ) {
        return;
      }
      setError(
        err instanceof Error
          ? err.message
          : "Failed to load achievements from server"
      );
    } finally {
      setIsLoading(false);
    }
  }, []);

  useEffect(() => {
    loadAchievements();
    return () => {
      if (abortControllerRef.current) {
        abortControllerRef.current.abort();
      }
    };
  }, [loadAchievements]);

  return (
    <section id="achievements" aria-labelledby="achievements-heading" className="space-y-4">
      <div className="flex flex-col gap-4 border-b border-[var(--color-border)] pb-3 sm:flex-row sm:items-end sm:justify-between">
        <div className="min-w-0">
          <h2
            id="achievements-heading"
            className="font-display text-2xl font-bold tracking-tight text-[var(--color-navy)] sm:text-3xl"
          >
            Sports Achievements
          </h2>
          <p className="mt-1.5 text-base text-[var(--color-navy-soft)]">
            Recent tournament victories, championship trophies, and campus athletic honors.
          </p>
        </div>

        {canManageContent && (
          <div className="flex shrink-0 flex-wrap gap-3">
            <Link
              to="/admin/content/new?kind=achievement"
              className="inline-flex items-center gap-2 rounded-xl bg-[var(--color-maroon)] px-5 py-2.5 text-base font-semibold text-white transition hover:bg-[var(--color-maroon-dark)]"
            >
              <Plus className="h-5 w-5" aria-hidden="true" />
              Add achievement
            </Link>
            <Link
              to="/admin/content"
              className="inline-flex items-center gap-2 rounded-xl border-2 border-[var(--color-border)] bg-white px-5 py-2.5 text-base font-semibold text-[var(--color-navy)] transition hover:border-[var(--color-maroon)] hover:text-[var(--color-maroon)]"
            >
              <Settings2 className="h-5 w-5" aria-hidden="true" />
              Manage content
            </Link>
          </div>
        )}
      </div>

      {/* Loading state */}
      {isLoading && (
        <div
          role="status"
          aria-live="polite"
          className="flex items-center justify-center py-10 rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)]"
        >
          <div className="flex items-center gap-3">
            <span className="inline-block h-4 w-4 animate-spin rounded-full border-2 border-[var(--color-maroon)] border-t-transparent" />
            <span className="text-base font-medium text-[var(--color-navy-soft)]">
              Loading achievements...
            </span>
          </div>
        </div>
      )}

      {/* Error state with retry */}
      {!isLoading && error && (
        <div
          role="alert"
          className="rounded-xl border border-red-200 bg-red-50 p-6 text-center space-y-3"
        >
          <p className="text-base font-semibold text-red-800">{error}</p>
          <div>
            <button
              type="button"
              onClick={loadAchievements}
              className="px-5 py-2.5 rounded-xl bg-[var(--color-maroon)] text-white text-base font-semibold hover:bg-[var(--color-maroon-dark)] transition cursor-pointer"
            >
              Retry
            </button>
          </div>
        </div>
      )}

      {/* Empty state */}
      {!isLoading && !error && items.length === 0 && (
        <div
          role="region"
          aria-label="No achievements"
          className="rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-8 text-center"
        >
          <p className="text-base text-[var(--color-navy-soft)]">
            No sports achievements published yet. Recent match achievements will appear here.
          </p>
        </div>
      )}

      {/* Populated items */}
      {!isLoading && !error && items.length > 0 && (
        <div className="grid gap-5 sm:grid-cols-2">
          {items.map((item) => {
            const hasImages = Array.isArray(item.imageUrls) && item.imageUrls.length > 0;
            return (
              <article
                key={item.id}
                className="overflow-hidden rounded-xl border border-[var(--color-border)] bg-white shadow-xs flex flex-col justify-between transition hover:shadow-md"
              >
                {/* Photos and videos (YouTube or direct video links) */}
                {hasImages && (
                  <div className="border-b border-[var(--color-border)]">
                    <MediaGallery urls={item.imageUrls!} title={item.title} />
                  </div>
                )}

                <div className="p-5 flex-1 flex flex-col justify-between">
                  <div>
                    <div className="flex items-center justify-between gap-2 mb-2">
                      <span className="inline-flex items-center px-3 py-1 rounded-full text-sm font-semibold bg-amber-50 text-amber-800 border border-amber-200">
                        Achievement
                      </span>
                      <time
                        dateTime={item.publishedAt}
                        className="text-sm text-[var(--color-navy-soft)] font-medium"
                      >
                        {formatContentDate(item.publishedAt)}
                      </time>
                    </div>
                    <h3 className="font-display font-semibold text-xl text-[var(--color-navy)] leading-snug">
                      {item.title}
                    </h3>
                    <p className="mt-2 text-base leading-relaxed text-[var(--color-navy-soft)] whitespace-pre-line">
                      {item.content}
                    </p>
                  </div>

                  {canManageContent && (
                    <div className="mt-4 flex justify-end border-t border-[var(--color-border)] pt-3">
                      <DeleteContentButton
                        id={item.id}
                        title={item.title}
                        kindLabel="achievement"
                        onDeleted={() =>
                          setItems((prev) => prev.filter((i) => i.id !== item.id))
                        }
                      />
                    </div>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}

