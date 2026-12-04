import { Link } from "react-router-dom";
import { Building2, Activity, Dumbbell, Clock, ArrowRight } from "lucide-react";

interface StatsStripProps {
  facilityCount?: number;
}

export function StatsStrip({ facilityCount }: StatsStripProps) {
  const cards = [
    {
      title: "Facilities",
      highlight: facilityCount !== undefined ? `${facilityCount} Venues` : "8 Venues",
      subtitle: "Courts, pool, hall & gym",
      icon: Building2,
      href: "#facilities",
      isExternal: true,
      actionText: "View all",
    },
    {
      title: "Padel Courts",
      highlight: "60-Min Slots",
      subtitle: "Online booking & QR pass",
      icon: Activity,
      href: "/padel",
      isExternal: false,
      actionText: "Book slot",
    },
    {
      title: "Gym Membership",
      highlight: "PKR 3,000",
      subtitle: "30-day access pass",
      icon: Dumbbell,
      href: "/membership",
      isExternal: false,
      actionText: "Get pass",
    },
    {
      title: "Operating Hours",
      highlight: "Weekly Timetables",
      subtitle: "Student, faculty & women's hours",
      icon: Clock,
      href: "#facilities",
      isExternal: true,
      actionText: "View schedule",
    },
  ];

  return (
    <div
      data-testid="stats-strip"
      className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4"
    >
      {cards.map((card) => {
        const Icon = card.icon;
        const CardInner = (
          <div className="group flex h-full flex-col justify-between rounded-2xl border border-[var(--color-border)] bg-[var(--color-surface)] p-5 transition-all hover:border-[var(--color-gold)] hover:shadow-md">
            <div>
              <span className="flex h-12 w-12 items-center justify-center rounded-xl bg-[var(--color-maroon)] text-[var(--color-gold-light)]">
                <Icon size={24} aria-hidden="true" />
              </span>
              <p className="mt-4 text-base font-semibold text-[var(--color-navy-soft)]">
                {card.title}
              </p>
              <p className="font-display mt-1 text-xl font-bold text-[var(--color-navy)] transition-colors group-hover:text-[var(--color-maroon)]">
                {card.highlight}
              </p>
              <p className="mt-1 text-sm leading-snug text-[var(--color-navy-soft)]">
                {card.subtitle}
              </p>
            </div>
            <div className="mt-4 flex items-center gap-1.5 text-base font-semibold text-[var(--color-maroon)]">
              <span>{card.actionText}</span>
              <ArrowRight
                size={18}
                aria-hidden="true"
                className="transition-transform group-hover:translate-x-1"
              />
            </div>
          </div>
        );

        return card.isExternal ? (
          <a key={card.title} href={card.href} className="block rounded-2xl">
            {CardInner}
          </a>
        ) : (
          <Link key={card.title} to={card.href} className="block rounded-2xl">
            {CardInner}
          </Link>
        );
      })}
    </div>
  );
}
