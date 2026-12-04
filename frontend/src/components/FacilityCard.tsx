import { Link, useNavigate } from "react-router-dom";
import {
  ArrowRight,
  Activity,
  Dumbbell,
  Waves,
  Feather,
  Goal,
  Target,
  CircleDot,
  type LucideIcon,
} from "lucide-react";
import type { Facility } from "../types";

export type FacilityAccessModel = "padel" | "gym" | "timetable";

export function getFacilityAccessModel(facility: { slug: string; name: string }): FacilityAccessModel {
  const s = facility.slug.toLowerCase();
  const n = facility.name.toLowerCase();
  if (s.includes("padel") || n.includes("padel")) {
    return "padel";
  }
  if (
    s.includes("gym") ||
    s.includes("fitness") ||
    n.includes("gym") ||
    n.includes("fitness")
  ) {
    return "gym";
  }
  return "timetable";
}

/** Picks a recognisable icon from the facility name (live data has no icon field). */
function getFacilityIcon(facility: { slug: string; name: string }): LucideIcon {
  const key = `${facility.slug} ${facility.name}`.toLowerCase();
  if (/swim|pool/.test(key)) return Waves;
  if (/gym|fitness/.test(key)) return Dumbbell;
  if (/badminton/.test(key)) return Feather;
  if (/football|futsal|soccer|cricket/.test(key)) return Goal;
  if (/squash|target/.test(key)) return Target;
  if (/basketball|volleyball|tennis|table/.test(key)) return CircleDot;
  return Activity;
}

export function FacilityCard({ facility }: { facility: Facility }) {
  const navigate = useNavigate();
  const accessModel = getFacilityAccessModel(facility);
  const Icon = getFacilityIcon(facility);

  const handleCardClick = (e: React.MouseEvent<HTMLElement>) => {
    // If the click is inside an explicit interactive link or button (e.g., Book Court, Get Pass, or an anchor tag), don't intercept it
    const target = e.target as HTMLElement;
    if (target.closest("a, button")) {
      return;
    }
    navigate(`/facilities/${facility.slug}`);
  };

  const statusLabels: Record<string, { label: string; badgeClass: string }> = {
    active: {
      label: "Active",
      badgeClass: "bg-emerald-50 text-emerald-700 border-emerald-200",
    },
    reserved: {
      label: "Reserved",
      badgeClass: "bg-purple-50 text-purple-700 border-purple-200",
    },
    maintenance: {
      label: "Maintenance",
      badgeClass: "bg-amber-50 text-amber-700 border-amber-200",
    },
    closed: {
      label: "Closed",
      badgeClass: "bg-gray-100 text-gray-600 border-gray-200",
    },
  };

  const statusInfo = statusLabels[facility.status] ?? {
    label: facility.status,
    badgeClass: "bg-gray-100 text-gray-600 border-gray-200",
  };

  const primaryBtn =
    "flex w-full items-center justify-center gap-2 rounded-xl px-4 py-3 text-base font-semibold text-white transition hover:brightness-110 active:scale-[0.98]";

  return (
    <article
      data-testid={`facility-card-${facility.slug}`}
      onClick={handleCardClick}
      className="group flex cursor-pointer flex-col justify-between rounded-2xl border border-[var(--color-border)] bg-[var(--color-surface)] p-5 transition-all hover:border-[var(--color-gold)] hover:shadow-md"
    >
      <div>
        {/* Top header row: Category Icon + Status Badge (only if non-active) */}
        <div className="flex items-start justify-between gap-2">
          <div className="flex h-14 w-14 items-center justify-center rounded-xl bg-[var(--color-maroon)] text-[var(--color-gold-light)] shadow-xs">
            <Icon size={28} aria-hidden="true" />
          </div>

          {facility.status !== "active" && (
            <span
              className={`rounded-full border px-3 py-1 text-sm font-semibold ${statusInfo.badgeClass}`}
            >
              {statusInfo.label}
            </span>
          )}
        </div>

        {/* Facility Name (with clickable link to detail page) */}
        <Link
          to={`/facilities/${facility.slug}`}
          className="font-display mt-4 block text-xl font-semibold leading-snug text-[var(--color-navy)] transition-colors hover:text-[var(--color-maroon)]"
        >
          {facility.name}
        </Link>

        {accessModel === "gym" && (
          <p className="mt-1.5 text-sm font-medium text-[var(--color-navy-soft)]">
            New Gym (Pass) &bull; Old Gym (Free)
          </p>
        )}

        {facility.status === "reserved" && facility.reservedFor && (
          <p className="mt-1.5 text-sm font-medium text-purple-700">
            Reserved for: {facility.reservedFor}
          </p>
        )}

        {facility.status !== "active" && facility.statusNote && (
          <p className="mt-1.5 line-clamp-2 text-sm text-gray-600">
            {facility.statusNote}
          </p>
        )}
      </div>

      {/* Action Area: one big, obvious button per card */}
      <div className="mt-5 border-t border-[var(--color-border)] pt-4">
        {accessModel === "padel" ? (
          <div className="space-y-2.5">
            <Link
              to={`/padel?facility=${encodeURIComponent(facility.slug)}`}
              className={`${primaryBtn} bg-[var(--color-maroon)]`}
            >
              Book Court
              <ArrowRight size={18} aria-hidden="true" />
            </Link>
            <Link
              to={`/facilities/${facility.slug}`}
              className="block py-1 text-center text-base font-medium text-[var(--color-navy-soft)] hover:text-[var(--color-maroon)] hover:underline"
            >
              Schedule
            </Link>
          </div>
        ) : accessModel === "gym" ? (
          <div className="space-y-2.5">
            <Link
              to="/membership"
              className={`${primaryBtn} bg-[var(--color-navy)]`}
            >
              Get Pass
              <ArrowRight size={18} aria-hidden="true" />
            </Link>
            <Link
              to={`/facilities/${facility.slug}`}
              className="block py-1 text-center text-base font-medium text-[var(--color-navy-soft)] hover:text-[var(--color-maroon)] hover:underline"
            >
              Schedule
            </Link>
          </div>
        ) : (
          <Link
            to={`/facilities/${facility.slug}`}
            className="flex w-full items-center justify-center gap-2 rounded-xl border-2 border-[var(--color-maroon)] px-4 py-3 text-base font-semibold text-[var(--color-maroon)] transition hover:bg-[var(--color-maroon)] hover:text-white active:scale-[0.98]"
          >
            <span>View Schedule</span>
            <ArrowRight
              size={18}
              aria-hidden="true"
              className="transition-transform group-hover:translate-x-1"
            />
          </Link>
        )}
      </div>
    </article>
  );
}
