import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
  ArrowLeft,
  AlertCircle,
  ShieldCheck,
  Eye,
  EyeOff,
  LogIn,
} from "lucide-react";
import { useAuth } from "../context/AuthContext";
import { ApiError } from "../api";
import { Navbar } from "../components/Navbar";
import { Footer } from "../components/Footer";

export function Login() {
  const navigate = useNavigate();
  const { user, login, logout } = useAuth();

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [validationErrors, setValidationErrors] = useState<{
    email?: string;
    password?: string;
  }>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [showPassword, setShowPassword] = useState(false);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isSubmitting) return;

    const errors: { email?: string; password?: string } = {};
    const trimmedEmail = email.trim();

    // Check actual API input limits
    if (!trimmedEmail) {
      errors.email = "Email address is required";
    } else if (trimmedEmail.length > 255) {
      errors.email = "Email address exceeds maximum allowable length (255 characters)";
    }

    // Preserve password bytes exactly as entered — DO NOT TRIM
    if (!password) {
      errors.password = "Password is required";
    } else if (password.length > 4096) {
      errors.password = "Password exceeds maximum allowable length";
    }

    if (Object.keys(errors).length > 0) {
      setValidationErrors(errors);
      return;
    }

    setValidationErrors({});
    setServerError(null);
    setIsSubmitting(true);

    try {
      await login({
        email: trimmedEmail,
        password: password,
      });
      // Redirect to public homepage upon successful sign in
      navigate("/", { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 401) {
          setServerError("Invalid email or password. Please check your credentials.");
        } else if (err.status === 429) {
          setServerError("Too many login attempts. Please wait a moment before trying again.");
        } else if (err.status === 503) {
          setServerError("Authentication service is busy or temporarily unavailable. Please retry shortly.");
        } else {
          setServerError(err.message || "Sign in failed due to a server error. Please try again.");
        }
      } else {
        setServerError("Network error: unable to reach the server. Please check your connection.");
      }
    } finally {
      setIsSubmitting(false);
    }
  };

  const initials = user
    ? user.displayName
        .split(/\s+/)
        .filter(Boolean)
        .slice(0, 2)
        .map((w) => w[0]?.toUpperCase())
        .join("")
    : "";

  return (
    <div className="flex min-h-screen flex-col justify-between bg-white">
      <Navbar />

      <main className="mx-auto flex w-full max-w-lg flex-col px-5 py-10 sm:px-6 sm:py-14">
        <div className="overflow-hidden rounded-3xl border border-[var(--color-border)] bg-white shadow-md">
          {/* Branded header band */}
          <div className="border-b-2 border-[var(--color-gold)] bg-[var(--color-maroon)] px-6 py-8 text-center">
            <img
              src="/giki-logo.png"
              alt="GIKI crest"
              className="mx-auto mb-4 h-20 w-20 rounded-full border-2 border-[var(--color-gold)] bg-[var(--color-navy)] p-2.5 object-contain"
            />
            <h1 className="font-display text-3xl font-bold tracking-wide text-[#F3E6C4]">
              Sign In
            </h1>
            <p className="mt-1.5 text-base text-[var(--color-gold-light)]">
              GIKI Sports Complex Management System
            </p>
          </div>

          <div className="p-6 sm:p-8">
            {user ? (
              /* Already authenticated state */
              <div className="space-y-5">
                <div className="rounded-2xl border border-[var(--color-border)] bg-[var(--color-surface)] p-5 text-center">
                  <span className="mx-auto mb-3 flex h-14 w-14 items-center justify-center rounded-full bg-[var(--color-maroon)] text-lg font-bold text-[var(--color-gold-light)]">
                    {initials || <ShieldCheck size={26} aria-hidden="true" />}
                  </span>
                  <p className="text-lg font-semibold text-[var(--color-navy)]">
                    Already Signed In
                  </p>
                  <p className="mt-1 text-base text-[var(--color-navy-soft)]">
                    Signed in as{" "}
                    <span className="font-semibold text-[var(--color-navy)]">
                      {user.displayName}
                    </span>{" "}
                    ({user.email})
                  </p>
                  <div className="mt-3 flex flex-wrap justify-center gap-2">
                    {user.roles.map((r) => (
                      <span
                        key={r}
                        className="rounded-full border border-[var(--color-border)] bg-white px-3 py-1 text-sm font-medium text-[var(--color-navy-soft)]"
                      >
                        {r}
                      </span>
                    ))}
                  </div>
                </div>

                <div className="flex flex-col gap-3 sm:flex-row">
                  <Link
                    to="/"
                    className="flex-1 rounded-xl bg-[var(--color-maroon)] px-5 py-3.5 text-center text-base font-semibold text-white transition hover:bg-[var(--color-maroon-dark)] active:scale-[0.98]"
                  >
                    Return to Home
                  </Link>
                  <button
                    type="button"
                    onClick={() => logout()}
                    className="rounded-xl border-2 border-[var(--color-border)] bg-white px-5 py-3.5 text-base font-semibold text-[var(--color-navy)] transition hover:border-[var(--color-maroon)] hover:text-[var(--color-maroon)] cursor-pointer"
                  >
                    Sign Out
                  </button>
                </div>
              </div>
            ) : (
              /* Sign in form */
              <form onSubmit={handleSubmit} noValidate className="space-y-5">
                <p className="text-base leading-relaxed text-[var(--color-navy-soft)]">
                  Enter your email and password to sign in to your account.
                </p>

                {serverError && (
                  <div
                    className="flex items-start gap-3 rounded-xl border border-red-200 bg-red-50 p-4 text-base text-red-800"
                    role="alert"
                  >
                    <AlertCircle className="mt-0.5 h-5 w-5 shrink-0 text-red-600" />
                    <span>{serverError}</span>
                  </div>
                )}

                {/* Email Field */}
                <div>
                  <label
                    htmlFor="login-email"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Email address
                  </label>
                  <input
                    id="login-email"
                    name="email"
                    type="email"
                    autoComplete="username"
                    placeholder="name@example.com"
                    required
                    maxLength={255}
                    value={email}
                    onChange={(e) => {
                      setEmail(e.target.value);
                      if (validationErrors.email) {
                        setValidationErrors((prev) => ({ ...prev, email: undefined }));
                      }
                    }}
                    disabled={isSubmitting}
                    className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500"
                  />
                  {validationErrors.email && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {validationErrors.email}
                    </p>
                  )}
                </div>

                {/* Password Field */}
                <div>
                  <label
                    htmlFor="login-password"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Password
                  </label>
                  <div className="relative">
                    <input
                      id="login-password"
                      name="password"
                      type={showPassword ? "text" : "password"}
                      autoComplete="current-password"
                      placeholder="Enter your password"
                      required
                      maxLength={4096}
                      value={password}
                      onChange={(e) => {
                        setPassword(e.target.value);
                        if (validationErrors.password) {
                          setValidationErrors((prev) => ({ ...prev, password: undefined }));
                        }
                      }}
                      disabled={isSubmitting}
                      className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500 pr-24"
                    />
                    <button
                      type="button"
                      onClick={() => setShowPassword((v) => !v)}
                      className="absolute inset-y-0 right-2 my-auto flex h-10 items-center gap-1.5 rounded-lg px-3 text-base font-semibold text-[var(--color-maroon)] hover:bg-[var(--color-surface)] cursor-pointer"
                    >
                      {showPassword ? (
                        <EyeOff size={20} aria-hidden="true" />
                      ) : (
                        <Eye size={20} aria-hidden="true" />
                      )}
                      <span>{showPassword ? "Hide" : "Show"}</span>
                    </button>
                  </div>
                  {validationErrors.password && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {validationErrors.password}
                    </p>
                  )}
                </div>

                {/* Submit Button */}
                <button
                  type="submit"
                  disabled={isSubmitting}
                  className="flex w-full items-center justify-center gap-2.5 rounded-xl bg-[var(--color-maroon)] px-5 py-4 text-lg font-semibold text-white shadow-sm transition hover:bg-[var(--color-maroon-dark)] active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-gold)] disabled:cursor-not-allowed disabled:opacity-60 cursor-pointer"
                >
                  {!isSubmitting && <LogIn size={22} aria-hidden="true" />}
                  {isSubmitting ? "Signing in..." : "Sign In"}
                </button>

                <p className="text-center text-base text-[var(--color-navy-soft)]">
                  New here?{" "}
                  <Link
                    to="/register"
                    className="font-semibold text-[var(--color-maroon)] hover:underline"
                  >
                    Create an account
                  </Link>
                </p>
              </form>
            )}

            {/* Back Navigation */}
            <div className="mt-7 border-t border-[var(--color-border)] pt-5 text-center">
              <Link
                to="/"
                className="inline-flex items-center gap-2 py-1 text-base font-semibold text-[var(--color-maroon)] hover:underline"
              >
                <ArrowLeft className="h-5 w-5" />
                Back to Sports Complex Home
              </Link>
            </div>
          </div>
        </div>
      </main>

      <div className="mx-auto w-full max-w-6xl px-5 pb-8 sm:px-6">
        <Footer />
      </div>
    </div>
  );
}
