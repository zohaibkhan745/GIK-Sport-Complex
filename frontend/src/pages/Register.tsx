import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
  ArrowLeft,
  AlertCircle,
  CheckCircle2,
  ShieldCheck,
  Eye,
  EyeOff,
  UserPlus,
} from "lucide-react";
import { useAuth } from "../context/AuthContext";
import { api, ApiError } from "../api";
import { Navbar } from "../components/Navbar";
import { Footer } from "../components/Footer";

interface FieldErrors {
  displayName?: string;
  email?: string;
  password?: string;
  confirmPassword?: string;
}

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
const MIN_PASSWORD_LENGTH = 8;
const MAX_PASSWORD_BYTES = 1024;

function capitalize(text: string): string {
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : text;
}

export function Register() {
  const navigate = useNavigate();
  const { user, login, logout } = useAuth();

  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [accountCreated, setAccountCreated] = useState(false);
  const [isSubmitting, setIsSubmitting] = useState(false);

  const clearFieldError = (field: keyof FieldErrors) => {
    if (fieldErrors[field]) {
      setFieldErrors((prev) => ({ ...prev, [field]: undefined }));
    }
  };

  const validate = (): FieldErrors => {
    const errors: FieldErrors = {};
    const trimmedName = displayName.trim();
    const trimmedEmail = email.trim();

    if (trimmedName.length < 2) {
      errors.displayName = "Please enter your full name";
    } else if (trimmedName.length > 100) {
      errors.displayName = "Name must be 100 characters or fewer";
    }

    if (!trimmedEmail) {
      errors.email = "Email address is required";
    } else if (trimmedEmail.length > 255) {
      errors.email = "Email address is too long";
    } else if (!EMAIL_PATTERN.test(trimmedEmail)) {
      errors.email = "Please enter a valid email address";
    }

    // Passwords are never trimmed: the exact characters typed are used.
    if (!password) {
      errors.password = "Password is required";
    } else if (Array.from(password).length < MIN_PASSWORD_LENGTH) {
      errors.password = "Password must be at least 8 characters";
    } else if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) {
      errors.password = "Password is too long";
    }

    if (!confirmPassword) {
      errors.confirmPassword = "Please type your password again";
    } else if (password && confirmPassword !== password) {
      errors.confirmPassword = "Passwords do not match";
    }

    return errors;
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isSubmitting) return;

    const errors = validate();
    if (Object.keys(errors).length > 0) {
      setFieldErrors(errors);
      return;
    }

    setFieldErrors({});
    setServerError(null);
    setIsSubmitting(true);

    const trimmedEmail = email.trim();

    try {
      await api.register({
        email: trimmedEmail,
        displayName: displayName.trim(),
        password,
      });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 409) {
          setServerError(
            "An account with this email address already exists. Please sign in instead."
          );
        } else if (err.status === 400) {
          setServerError(capitalize(err.message));
        } else if (err.status === 429) {
          setServerError("Too many sign-up attempts. Please wait a few minutes before trying again.");
        } else if (err.status === 503) {
          setServerError("The service is busy or temporarily unavailable. Please try again shortly.");
        } else if (err.status === 404 || err.status === 405) {
          setServerError("Sign-up is not available right now. Please try again later.");
        } else {
          setServerError(err.message || "Sign-up failed due to a server error. Please try again.");
        }
      } else {
        setServerError("Network error: unable to reach the server. Please check your connection.");
      }
      setIsSubmitting(false);
      return;
    }

    // Account exists now. Sign the new user in straight away.
    try {
      await login({ email: trimmedEmail, password });
      navigate("/", { replace: true });
    } catch {
      setAccountCreated(true);
      setIsSubmitting(false);
    }
  };

  const eyeToggle = (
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
  );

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
              Create Account
            </h1>
            <p className="mt-1.5 text-base text-[var(--color-gold-light)]">
              GIKI Sports Complex
            </p>
          </div>

          <div className="p-6 sm:p-8">
            {accountCreated ? (
              /* Account created, but automatic sign-in did not succeed */
              <div className="space-y-5 text-center" role="status">
                <CheckCircle2 className="mx-auto h-12 w-12 text-emerald-600" aria-hidden="true" />
                <p className="text-lg font-semibold text-[var(--color-navy)]">
                  Your account has been created
                </p>
                <p className="text-base text-[var(--color-navy-soft)]">
                  We could not sign you in automatically. Please sign in with your new email and password.
                </p>
                <Link
                  to="/login"
                  className="block rounded-xl bg-[var(--color-maroon)] px-5 py-3.5 text-base font-semibold text-white transition hover:bg-[var(--color-maroon-dark)]"
                >
                  Go to Sign In
                </Link>
              </div>
            ) : user ? (
              /* Already authenticated state */
              <div className="space-y-5">
                <div className="rounded-2xl border border-[var(--color-border)] bg-[var(--color-surface)] p-5 text-center">
                  <ShieldCheck className="mx-auto mb-2 h-8 w-8 text-[var(--color-maroon)]" aria-hidden="true" />
                  <p className="text-lg font-semibold text-[var(--color-navy)]">
                    You are already signed in
                  </p>
                  <p className="mt-1 text-base text-[var(--color-navy-soft)]">
                    Signed in as{" "}
                    <span className="font-semibold text-[var(--color-navy)]">{user.displayName}</span>{" "}
                    ({user.email})
                  </p>
                </div>
                <div className="flex flex-col gap-3 sm:flex-row">
                  <Link
                    to="/"
                    className="flex-1 rounded-xl bg-[var(--color-maroon)] px-5 py-3.5 text-center text-base font-semibold text-white transition hover:bg-[var(--color-maroon-dark)]"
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
              <form onSubmit={handleSubmit} noValidate className="space-y-5">
                <p className="text-base leading-relaxed text-[var(--color-navy-soft)]">
                  Fill in the details below to create your account. It only takes a minute.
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

                {/* Full name */}
                <div>
                  <label
                    htmlFor="register-name"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Full name
                  </label>
                  <input
                    id="register-name"
                    name="displayName"
                    type="text"
                    autoComplete="name"
                    placeholder="e.g. Ayesha Khan"
                    required
                    maxLength={100}
                    value={displayName}
                    onChange={(e) => {
                      setDisplayName(e.target.value);
                      clearFieldError("displayName");
                    }}
                    disabled={isSubmitting}
                    className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500"
                  />
                  {fieldErrors.displayName && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {fieldErrors.displayName}
                    </p>
                  )}
                </div>

                {/* Email */}
                <div>
                  <label
                    htmlFor="register-email"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Email address
                  </label>
                  <input
                    id="register-email"
                    name="email"
                    type="email"
                    autoComplete="username"
                    placeholder="name@example.com"
                    required
                    maxLength={255}
                    value={email}
                    onChange={(e) => {
                      setEmail(e.target.value);
                      clearFieldError("email");
                    }}
                    disabled={isSubmitting}
                    className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500"
                  />
                  {fieldErrors.email && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {fieldErrors.email}
                    </p>
                  )}
                </div>

                {/* Password */}
                <div>
                  <label
                    htmlFor="register-password"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Password
                  </label>
                  <div className="relative">
                    <input
                      id="register-password"
                      name="password"
                      type={showPassword ? "text" : "password"}
                      autoComplete="new-password"
                      placeholder="At least 8 characters"
                      required
                      value={password}
                      onChange={(e) => {
                        setPassword(e.target.value);
                        clearFieldError("password");
                      }}
                      disabled={isSubmitting}
                      className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500 pr-24"
                    />
                    {eyeToggle}
                  </div>
                  <p className="mt-1.5 text-sm text-[var(--color-navy-soft)]">
                    Use at least 8 characters. A mix of letters and numbers is best.
                  </p>
                  {fieldErrors.password && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {fieldErrors.password}
                    </p>
                  )}
                </div>

                {/* Confirm password */}
                <div>
                  <label
                    htmlFor="register-confirm"
                    className="mb-1.5 block text-base font-semibold text-[var(--color-navy)]"
                  >
                    Confirm password
                  </label>
                  <input
                    id="register-confirm"
                    name="confirmPassword"
                    type={showPassword ? "text" : "password"}
                    autoComplete="new-password"
                    placeholder="Type your password again"
                    required
                    value={confirmPassword}
                    onChange={(e) => {
                      setConfirmPassword(e.target.value);
                      clearFieldError("confirmPassword");
                    }}
                    disabled={isSubmitting}
                    className="w-full rounded-xl border-2 border-[var(--color-border)] bg-white px-4 py-3.5 text-base text-[var(--color-navy)] placeholder:text-gray-400 focus:border-[var(--color-gold)] focus:outline-none focus:ring-2 focus:ring-[var(--color-gold)]/40 disabled:bg-gray-50 disabled:text-gray-500"
                  />
                  {fieldErrors.confirmPassword && (
                    <p className="mt-1.5 text-base font-medium text-red-600" role="alert">
                      {fieldErrors.confirmPassword}
                    </p>
                  )}
                </div>

                <button
                  type="submit"
                  disabled={isSubmitting}
                  className="flex w-full items-center justify-center gap-2.5 rounded-xl bg-[var(--color-maroon)] px-5 py-4 text-lg font-semibold text-white shadow-sm transition hover:bg-[var(--color-maroon-dark)] active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--color-gold)] disabled:cursor-not-allowed disabled:opacity-60 cursor-pointer"
                >
                  {!isSubmitting && <UserPlus size={22} aria-hidden="true" />}
                  {isSubmitting ? "Creating account..." : "Create Account"}
                </button>

                <p className="text-center text-base text-[var(--color-navy-soft)]">
                  Already have an account?{" "}
                  <Link
                    to="/login"
                    className="font-semibold text-[var(--color-maroon)] hover:underline"
                  >
                    Sign in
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
