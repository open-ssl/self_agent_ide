import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn } from "@/lib/utils";

/** One-line "Plan: N items — show details" summary that expands to the full assistant text. */
export function CollapsedProse({
  count,
  children,
}: {
  count: number;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button
        className="flex items-center gap-1 text-[12px] text-muted-foreground hover:text-foreground"
        onClick={() => setOpen(!open)}
      >
        <ChevronRight
          className={cn("h-3.5 w-3.5 shrink-0 transition-transform", open && "rotate-90")}
        />
        <span>
          Plan: {count} {count === 1 ? "item" : "items"} — {open ? "hide details" : "show details"}
        </span>
      </button>
      {open && <div className="mt-1">{children}</div>}
    </div>
  );
}
