import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { History, Pencil, Search, Trash2 } from "lucide-react";
import type { Chat, ChatSummary } from "@shared/types";
import { cn } from "@/lib/utils";
import { Tip } from "@/components/ui/tooltip";

function relTime(t: number) {
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return "now";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

/** "HH:MM" today, "DD.MM HH:MM" on other days, with the year if it is not this year. */
export function whenLabel(ts: number, now = new Date()): string {
  const d = new Date(ts);
  const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (d.toDateString() === now.toDateString()) return time;
  const dd = String(d.getDate()).padStart(2, "0");
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const year = d.getFullYear() === now.getFullYear() ? "" : `.${d.getFullYear()}`;
  return `${dd}.${mm}${year} ${time}`;
}

/** Clock button that opens a searchable list of the project's chats (instead of a plain select). */
export function ChatHistory({
  chats,
  activeId,
  current,
  onSelect,
  onDelete,
  onRename,
  onJump,
}: {
  chats: ChatSummary[];
  activeId: string | null;
  current?: Chat;
  onSelect(id: string): void;
  onDelete(c: ChatSummary): void;
  onRename(c: ChatSummary): void;
  onJump(itemId: string): void;
}) {
  const [tab, setTab] = useState<"chat" | "all">("chat");
  const [open, setOpen] = useState(false);
  const anchorRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ top: 0, right: 8 });
  const [q, setQ] = useState("");
  const [idx, setIdx] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);

  // "This chat": your messages in the current conversation, newest last, to jump around a long chat.
  const turns = useMemo(() => {
    const n = q.trim().toLowerCase();
    // Newest first.
    return (current?.items ?? [])
      .flatMap((i) =>
        i.kind === "user" && (!n || i.text.toLowerCase().includes(n)) ? [i] : [],
      )
      .reverse();
  }, [current, q]);
  const items = useMemo(() => {
    const n = q.trim().toLowerCase();
    return [...chats]
      .sort((a, b) => b.updatedAt - a.updatedAt)
      .filter((c) => !n || (c.title || "Untitled").toLowerCase().includes(n));
  }, [chats, q]);

  useEffect(() => {
    if (open) {
      setQ("");
      setIdx(
        tab === "chat" ? 0 : Math.max(0, items.findIndex((c) => c.id === activeId)),
      );
    }
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => setIdx(0), [q]);
  useEffect(() => {
    listRef.current
      ?.querySelector(`[data-idx="${idx}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [idx]);

  const count = tab === "chat" ? turns.length : items.length;
  const pick = (c: ChatSummary | undefined) => {
    if (!c) return;
    onSelect(c.id);
    setOpen(false);
  };

  return (
    <div className="relative" ref={anchorRef}>
      <Tip content="Chat history">
        <button
          className={cn(
            "flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground",
            open && "bg-accent text-foreground",
          )}
          onClick={() => {
            const r = anchorRef.current?.getBoundingClientRect();
            if (r)
              setPos({
                top: r.bottom + 4,
                right: Math.max(8, window.innerWidth - r.right),
              });
            setOpen((v) => !v);
          }}
        >
          <History className="h-4 w-4" />
        </button>
      </Tip>
      {open &&
        createPortal(
          <>
            {/* Portal + fixed position: the agent panel clips overflow, so the popup must live at the body level. */}
            <div
              className="fixed inset-0 z-[90]"
              onMouseDown={() => setOpen(false)}
            />
            <div
              className="fixed z-[91] flex w-[400px] max-w-[calc(100vw-16px)] flex-col overflow-hidden rounded-lg border border-border bg-panel shadow-2xl"
              style={{
                top: pos.top,
                right: pos.right,
                maxHeight: `calc(100vh - ${pos.top + 8}px)`,
              }}
            >
              <div className="flex gap-1 p-1.5 pb-0">
                {(
                  [
                    ["chat", "This chat"],
                    ["all", "All chats"],
                  ] as const
                ).map(([k, l]) => (
                  <button
                    key={k}
                    onClick={() => (setTab(k), setIdx(0))}
                    className={cn(
                      "flex-1 rounded-md py-1 text-[12px]",
                      tab === k
                        ? "bg-accent text-foreground"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {l}
                  </button>
                ))}
              </div>
              <div className="flex items-center gap-2 border-b border-border px-2.5">
                <Search className="h-3.5 w-3.5 text-muted-foreground" />
                <input
                  autoFocus
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "ArrowDown")
                      e.preventDefault(),
                        setIdx((i) => Math.min(i + 1, count - 1));
                    else if (e.key === "ArrowUp")
                      e.preventDefault(), setIdx((i) => Math.max(i - 1, 0));
                    else if (e.key === "Enter")
                      e.preventDefault(),
                        tab === "chat"
                          ? turns[idx] &&
                            (onJump(turns[idx].id), setOpen(false))
                          : pick(items[idx]);
                    else if (e.key === "Escape")
                      e.preventDefault(), e.stopPropagation(), setOpen(false);
                  }}
                  placeholder={
                    tab === "chat" ? "Search this chat…" : "Search chats…"
                  }
                  className="h-9 min-w-0 flex-1 bg-transparent text-[13px] outline-none placeholder:text-muted-foreground"
                />
              </div>
              <div ref={listRef} className="max-h-80 min-h-0 overflow-auto p-1">
                {tab === "chat" &&
                  turns.map((t, i) => (
                    <div
                      key={t.id}
                      data-idx={i}
                      onMouseMove={() => setIdx(i)}
                      onClick={() => (onJump(t.id), setOpen(false))}
                      className={cn(
                        "flex cursor-default items-start gap-2 rounded-md px-2 py-1.5",
                        i === idx && "bg-accent",
                      )}
                    >
                      <span className="mt-0.5 shrink-0 text-[11px] tabular-nums text-muted-foreground">
                        {whenLabel(t.ts)}
                      </span>
                      <span className="line-clamp-2 min-w-0 flex-1 text-[13px]">
                        {t.text || "(attachment / command)"}
                      </span>
                    </div>
                  ))}
                {tab === "chat" && !turns.length && (
                  <div className="px-2 py-3 text-[12px] text-muted-foreground">
                    {current
                      ? q
                        ? "Nothing found"
                        : "No messages in this chat yet"
                      : "No chat selected"}
                  </div>
                )}
                {tab === "all" &&
                  items.map((c, i) => (
                    <div
                      key={c.id}
                      data-idx={i}
                      onMouseMove={() => setIdx(i)}
                      onClick={() => pick(c)}
                      className={cn(
                        "group flex cursor-default items-center gap-2 rounded-md px-2 py-1.5",
                        i === idx && "bg-accent",
                        c.id === activeId && "font-medium",
                      )}
                    >
                      <span
                        className={cn(
                          "h-1.5 w-1.5 shrink-0 rounded-full",
                          c.status === "running"
                            ? "animate-pulse bg-success"
                            : c.status === "error"
                              ? "bg-destructive"
                              : "bg-muted-foreground/50",
                        )}
                      />
                      <span
                        className={cn(
                          "min-w-0 flex-1 truncate text-[13px]",
                          c.archived && "text-muted-foreground",
                        )}
                      >
                        {c.title || "Untitled"}
                      </span>
                      {c.archived && (
                        <span className="shrink-0 rounded border border-border px-1 text-[10px] text-muted-foreground">
                          archived
                        </span>
                      )}
                      <span className="shrink-0 text-[11px] text-muted-foreground">
                        {relTime(c.updatedAt)}
                      </span>
                      <button
                        title="Rename chat"
                        className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-background hover:text-foreground group-hover:opacity-100"
                        onClick={(e) => (
                          e.stopPropagation(), setOpen(false), onRename(c)
                        )}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        title="Delete permanently"
                        className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-background hover:text-foreground group-hover:opacity-100"
                        onClick={(e) => (e.stopPropagation(), onDelete(c))}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))}
                {tab === "all" && !items.length && (
                  <div className="px-2 py-3 text-[12px] text-muted-foreground">
                    {q ? "No chats found" : "No chats yet"}
                  </div>
                )}
              </div>
            </div>
          </>,
          document.body,
        )}
    </div>
  );
}
