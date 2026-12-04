import { MapPin } from "lucide-react";

export function Footer() {
  return (
    <footer className="mt-10 flex flex-col items-center justify-between gap-3 border-t border-[var(--color-border)] pt-6 pb-8 text-base text-[var(--color-navy-soft)] sm:flex-row">
      <p className="flex items-center gap-2">
        <MapPin size={18} className="text-[var(--color-maroon)]" aria-hidden="true" />
        <span>GIKI Sports Complex, Topi, Khyber Pakhtunkhwa</span>
      </p>
      <p className="text-sm">Ghulam Ishaq Khan Institute</p>
    </footer>
  );
}
