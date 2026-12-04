import { Link } from "react-router-dom";
import { CalendarCheck, CalendarDays } from "lucide-react";

export function Hero() {
  return (
    <section className="relative overflow-hidden rounded-3xl border-2 border-[var(--color-gold)] bg-radial-[at_top] from-[#8B1E2D] to-[var(--color-maroon)] px-6 py-14 text-center shadow-sm sm:py-20">
      {/* Subtle background ambient pattern */}
      <div
        className="pointer-events-none absolute inset-0 opacity-10"
        style={{
          backgroundImage:
            "radial-gradient(#F3E6C4 1px, transparent 1px), radial-gradient(#F3E6C4 1px, transparent 1px)",
          backgroundSize: "24px 24px",
          backgroundPosition: "0 0, 12px 12px",
        }}
        aria-hidden="true"
      />

      <div className="relative z-10 mx-auto max-w-3xl">
        <img
          src="/giki-logo.png"
          alt="GIKI crest"
          className="mx-auto mb-5 h-24 w-24 rounded-full border-2 border-[var(--color-gold)] bg-[var(--color-navy)] p-3 object-contain shadow-md"
        />
        <p className="text-base font-medium tracking-wide text-[var(--color-gold-light)]">
          Ghulam Ishaq Khan Institute
        </p>
        <h1 className="font-display mt-2 text-4xl font-bold tracking-tight text-[#F3E6C4] sm:text-5xl">
          GIKI Sports Complex
        </h1>
        <p className="mx-auto mt-4 max-w-xl text-lg leading-relaxed text-[var(--color-gold-light)]">
          Find a sport, check the timings and book your slot, all in one place.
        </p>

        {/* Two big, clear actions */}
        <div className="mt-8 flex flex-col items-stretch justify-center gap-3 sm:flex-row sm:items-center sm:gap-4">
          <Link
            to="/padel"
            className="inline-flex items-center justify-center gap-2.5 rounded-xl bg-[var(--color-gold)] px-8 py-4 text-base font-bold text-[var(--color-navy)] shadow-md transition hover:brightness-110 active:scale-[0.98]"
          >
            <CalendarCheck size={22} aria-hidden="true" />
            Book a slot
          </Link>
          <a
            href="#facilities"
            className="inline-flex items-center justify-center gap-2.5 rounded-xl border-2 border-[var(--color-gold)] px-8 py-4 text-base font-semibold text-[#F3E6C4] transition hover:bg-black/25 active:scale-[0.98]"
          >
            <CalendarDays size={22} aria-hidden="true" />
            View schedule
          </a>
        </div>
      </div>
    </section>
  );
}
