import { useState } from "react";
import { Link } from "react-router-dom";
import { Menu, X } from "lucide-react";
import { useAuth } from "../context/AuthContext";

export function Navbar() {
  const [open, setOpen] = useState(false);
  const [isLoggingOut, setIsLoggingOut] = useState(false);
  const {
    user,
    checkError,
    logoutError,
    logout,
    retryCheckSession,
    clearLogoutError,
  } = useAuth();

  const links = [
    { label: "Facilities", href: "/#facilities" },
    { label: "Announcements", href: "/#announcements" },
    { label: "Achievements", href: "/#achievements" },
    { label: "Book a slot", href: "/padel" },
    { label: "Gym Pass", href: "/membership" },
  ];

  const canManageContent = Boolean(
    user &&
      (user.roles.includes("sports_director") ||
        user.roles.includes("super_admin"))
  );

  const handleLogout = async () => {
    setIsLoggingOut(true);
    clearLogoutError();
    try {
      await logout();
    } catch {
      // logoutError is recorded in AuthContext and displayed
    } finally {
      setIsLoggingOut(false);
    }
  };

  return (
    <header className="sticky top-0 z-30 border-b border-[var(--color-border)] bg-white/90 backdrop-blur">
      {logoutError && (
        <div className="bg-red-50 border-b border-red-200 px-6 py-2 text-xs text-red-800 flex items-center justify-between">
          <span>Sign out failed: {logoutError}</span>
          <div className="flex items-center gap-3">
            <button
              onClick={handleLogout}
              disabled={isLoggingOut}
              className="font-semibold text-red-900 underline cursor-pointer hover:text-red-950"
            >
              {isLoggingOut ? "Retrying..." : "Retry Sign Out"}
            </button>
            <button
              onClick={clearLogoutError}
              className="text-red-700 hover:text-red-900 font-bold"
              aria-label="Dismiss sign out error"
            >
              &times;
            </button>
          </div>
        </div>
      )}

      <div className="mx-auto flex max-w-6xl items-center justify-between px-5 py-3 sm:px-6">
        <Link to="/" className="flex min-w-0 items-center gap-3">
          <img src="/giki-logo.png" alt="GIKI crest" className="h-11 w-11 shrink-0 object-contain sm:h-12 sm:w-12" />
          <span className="font-display text-lg font-semibold leading-tight tracking-wide sm:text-xl text-[var(--color-navy)]">
            GIKI Sports Complex
          </span>
        </Link>

        {/* Desktop Navigation */}
        <nav className="hidden items-center gap-4 xl:flex">
          {links.map((l) => (
            <a
              key={l.label}
              href={l.href}
              className="whitespace-nowrap text-base font-medium text-[var(--color-navy-soft)] transition-colors hover:text-[var(--color-maroon)]"
            >
              {l.label}
            </a>
          ))}

          {canManageContent && (
            <Link
              to="/admin/content"
              className="whitespace-nowrap text-base font-semibold text-[var(--color-navy-soft)] transition-colors hover:text-[var(--color-maroon)]"
            >
              Manage content
            </Link>
          )}

          {user && (
            <Link
              to="/wallet"
              className="whitespace-nowrap text-base font-semibold text-[var(--color-navy-soft)] transition-colors hover:text-[var(--color-maroon)]"
            >
              My wallet
            </Link>
          )}

          {/* Session check retry badge when server or network is unreachable */}
          {checkError && (
            <div className="flex items-center gap-1.5 rounded bg-amber-50 px-2.5 py-1 text-xs text-amber-800 border border-amber-200">
              <span>Session check failed</span>
              <button
                onClick={() => retryCheckSession()}
                className="font-medium text-[var(--color-maroon)] underline cursor-pointer hover:text-[var(--color-maroon-dark)]"
              >
                Retry
              </button>
            </div>
          )}

          {/* User authentication actions */}
          {user ? (
            <div className="flex items-center gap-3 pl-2 border-l border-[var(--color-border)]">
              <span className="text-sm font-semibold text-[var(--color-navy)]">
                {user.displayName}
              </span>
              <button
                onClick={handleLogout}
                disabled={isLoggingOut}
                className="rounded-xl border border-[var(--color-border)] bg-white px-4 py-2 text-base font-semibold text-[var(--color-navy)] transition hover:bg-[var(--color-surface)] hover:text-[var(--color-maroon)] focus-visible:outline-2 focus-visible:outline-[var(--color-gold)] disabled:opacity-50 cursor-pointer"
              >
                {isLoggingOut ? "Signing out..." : "Sign Out"}
              </button>
            </div>
          ) : (
            <Link
              to="/login"
              className="whitespace-nowrap rounded-xl bg-[var(--color-maroon)] px-5 py-2.5 text-base font-semibold text-white shadow-sm transition hover:bg-[var(--color-maroon-dark)] focus-visible:outline-2 focus-visible:outline-[var(--color-gold)]"
            >
              Sign In
            </Link>
          )}
        </nav>

        {/* Mobile menu trigger */}
        <button
          className="shrink-0 rounded-lg p-2.5 text-[var(--color-navy)] xl:hidden cursor-pointer"
          onClick={() => setOpen((o) => !o)}
          aria-label={open ? "Close menu" : "Open menu"}
          aria-expanded={open}
        >
          {open ? <X size={28} /> : <Menu size={28} />}
        </button>
      </div>

      {/* Mobile Navigation */}
      {open && (
        <nav className="flex flex-col gap-0.5 border-t border-[var(--color-border)] px-5 py-3 xl:hidden">
          {links.map((l) => (
            <a
              key={l.label}
              href={l.href}
              onClick={() => setOpen(false)}
              className="py-3 text-lg font-medium text-[var(--color-navy-soft)]"
            >
              {l.label}
            </a>
          ))}

          {canManageContent && (
            <Link
              to="/admin/content"
              onClick={() => setOpen(false)}
              className="py-3 text-lg font-semibold text-[var(--color-navy-soft)] hover:text-[var(--color-maroon)]"
            >
              Manage content
            </Link>
          )}

          {user && (
            <Link
              to="/wallet"
              onClick={() => setOpen(false)}
              className="py-3 text-lg font-semibold text-[var(--color-navy-soft)] hover:text-[var(--color-maroon)]"
            >
              My wallet
            </Link>
          )}

          <div className="border-t border-[var(--color-border)] pt-3 mt-1 flex flex-col gap-2">
            {checkError && (
              <div className="flex items-center justify-between py-1 text-xs text-amber-800">
                <span>Session check failed</span>
                <button
                  onClick={() => retryCheckSession()}
                  className="font-medium text-[var(--color-maroon)] underline"
                >
                  Retry
                </button>
              </div>
            )}

            {user ? (
              <div className="flex flex-col gap-2">
                <span className="text-sm font-semibold text-[var(--color-navy)]">
                  {user.displayName}
                </span>
                <button
                  onClick={async () => {
                    setOpen(false);
                    await handleLogout();
                  }}
                  disabled={isLoggingOut}
                  className="text-left text-lg font-semibold text-[var(--color-maroon)] hover:underline"
                >
                  {isLoggingOut ? "Signing out..." : "Sign Out"}
                </button>
              </div>
            ) : (
              <Link
                to="/login"
                onClick={() => setOpen(false)}
                className="inline-block py-2 text-lg font-semibold text-[var(--color-maroon)]"
              >
                Sign In
              </Link>
            )}
          </div>
        </nav>
      )}
    </header>
  );
}
