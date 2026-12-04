import { useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import { api, ApiError } from "../api";

interface DeleteContentButtonProps {
  id: string;
  title: string;
  kindLabel: "announcement" | "achievement";
  onDeleted: () => void;
}

export function DeleteContentButton({
  id,
  title,
  kindLabel,
  onDeleted,
}: DeleteContentButtonProps) {
  const [isOpen, setIsOpen] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Escape closes the dialog (unless a delete is in progress)
  useEffect(() => {
    if (!isOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !isDeleting) setIsOpen(false);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isOpen, isDeleting]);

  const handleDelete = async () => {
    if (isDeleting) return;
    setIsDeleting(true);
    setError(null);
    try {
      await api.deleteContent(id);
      setIsOpen(false);
      onDeleted();
    } catch (err: unknown) {
      if (err instanceof ApiError && (err.status === 404 || err.status === 405)) {
        setError(
          "The server does not have a delete route yet (DELETE /api/admin/content/:id). The backend must add it before this button can work."
        );
      } else if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
        setError("You do not have permission to delete this item.");
      } else {
        setError(
          err instanceof Error ? err.message : `Failed to delete ${kindLabel}.`
        );
      }
    } finally {
      setIsDeleting(false);
    }
  };

  return (
    <>
      <button
        type="button"
        onClick={() => {
          setError(null);
          setIsOpen(true);
        }}
        className="inline-flex items-center gap-2 rounded-lg border border-red-200 bg-white px-3.5 py-2 text-sm font-semibold text-red-700 transition hover:bg-red-50 cursor-pointer"
      >
        <Trash2 className="h-4 w-4" aria-hidden="true" />
        Delete {kindLabel}
      </button>

      {isOpen && (
        <div
          role="alertdialog"
          aria-modal="true"
          aria-labelledby={`delete-title-${id}`}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
          onClick={() => !isDeleting && setIsOpen(false)}
        >
          <div
            className="w-full max-w-md rounded-xl border border-[var(--color-border)] bg-white p-6 shadow-xl"
            onClick={(e) => e.stopPropagation()}
          >
            <h3
              id={`delete-title-${id}`}
              className="text-lg font-bold text-[var(--color-navy)]"
            >
              Delete {kindLabel}?
            </h3>
            <p className="mt-2 text-sm leading-relaxed text-[var(--color-navy-soft)]">
              Are you sure you want to delete{" "}
              <span className="font-semibold text-[var(--color-navy)]">
                "{title}"
              </span>
              ? It will be removed from the public page. This cannot be undone.
            </p>

            {error && (
              <p
                role="alert"
                className="mt-3 rounded border border-red-200 bg-red-50 p-2.5 text-sm text-red-800"
              >
                {error}
              </p>
            )}

            <div className="mt-6 flex justify-end gap-3">
              <button
                type="button"
                onClick={() => setIsOpen(false)}
                disabled={isDeleting}
                autoFocus
                className="rounded-md border border-[var(--color-border)] bg-white px-4 py-2 text-sm font-semibold text-[var(--color-navy)] transition hover:bg-[var(--color-surface)] disabled:opacity-50 cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                onClick={handleDelete}
                disabled={isDeleting}
                className="inline-flex items-center gap-2 rounded-md bg-red-700 px-4 py-2 text-sm font-semibold text-white transition hover:bg-red-800 disabled:opacity-50 cursor-pointer"
              >
                {isDeleting && (
                  <span className="inline-block h-3.5 w-3.5 animate-spin rounded-full border-2 border-white border-t-transparent" />
                )}
                {isDeleting ? "Deleting..." : "Yes, delete"}
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
