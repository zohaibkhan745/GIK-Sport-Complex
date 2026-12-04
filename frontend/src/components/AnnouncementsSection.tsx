import { useEffect, useState, useCallback, useRef } from "react";
import { Link } from "react-router-dom";
import { Plus, Settings2 } from "lucide-react";
import { api } from "../api";
import { useAuth } from "../context/AuthContext";
import type { PublicContentItem } from "../types";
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

export function AnnouncementsSection() {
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

  const loadAnnouncements = useCallback(async () => {
    if (abortControllerRef.current) {
      abortControllerRef.current.abort();
    }
    const controller = new AbortController();
    abortControllerRef.current = controller;

    setIsLoading(true);
    setError(null);

    try {
      const data = await api.getAnnouncements({ signal: controller.signal });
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
          : "Failed to load announcements from server"
      );
    } finally {
      setIsLoading(false);
    }
  }, []);

  useEffect(() => {
    loadAnnouncements();
    return () => {
      if (abortControllerRef.current) {
        abortControllerRef.current.abort();
      }
    };
  }, [loadAnnouncements]);

  return (
    <section id="announcements" aria-labelledby="announcements-heading" className="space-y-4">
      <div className="flex flex-col gap-4 border-b border-[var(--color-border)] pb-3 sm:flex-row sm:items-end sm:justify-between">
        <div className="min-w-0">
          <h2
            id="announcements-heading"
            className="font-display text-2xl font-bold tracking-tight text-[var(--color-navy)] sm:text-3xl"
          >
            Campus Announcements
          </h2>
          <p className="mt-1.5 text-base text-[var(--color-navy-soft)]">
            Official notices, court maintenance schedules, and operational updates.
          </p>
        </div>

        {canManageContent && (
          <div className="flex shrink-0 flex-wrap gap-3">
            <Link
              to="/admin/content/new?kind=announcement"
              className="inline-flex items-center gap-2 rounded-xl bg-[var(--color-maroon)] px-5 py-2.5 text-base font-semibold text-white transition hover:bg-[var(--color-maroon-dark)]"
            >
              <Plus className="h-5 w-5" aria-hidden="true" />
              Add announcement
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
              Loading announcements...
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
              onClick={loadAnnouncements}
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
          aria-label="No announcements"
          className="rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-8 text-center"
        >
          <p className="text-base text-[var(--color-navy-soft)]">
            No announcements published yet. Check back soon for campus sports updates.
          </p>
        </div>
      )}

      {/* Populated items */}
      {!isLoading && !error && items.length > 0 && (
        <div className="grid gap-4 sm:grid-cols-2">
          {items.map((item) => (
            <article
              key={item.id}
              className="rounded-xl border border-[var(--color-border)] bg-white p-5 shadow-xs flex flex-col justify-between"
            >
              <div>
                <div className="flex items-center justify-between gap-2 mb-2">
                  <span className="inline-flex items-center px-3 py-1 rounded-full text-sm font-semibold bg-blue-50 text-blue-700 border border-blue-200">
                    Announcement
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
                    kindLabel="announcement"
                    onDeleted={() =>
                      setItems((prev) => prev.filter((i) => i.id !== item.id))
                    }
                  />
                </div>
              )}
            </article>
          ))}
        </div>
      )}
    </section>
  );
}

