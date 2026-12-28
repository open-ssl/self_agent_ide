import { sentPromptOf } from './sentPrompt'
import { modeIcon } from "./ComposerToolbar";
import { Tip } from "@/components/ui/tooltip";
import { AutoModeChip } from "./AutoModeChip";
import { ReviewBlock } from "./ReviewBlock";
import { HandoverBlock } from "./HandoverBlock";
import { EvidenceReport, TestHookBadge } from "./EvidenceReport";
import { parseEvidence, parseTestHook } from "@shared/evidence";
import { planVersions, type PlanVersion } from "@/store/plans";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  ArrowDown,
  ArrowUp,
  Check,
  ChevronRight,
  Copy,
  FileText,
  GitBranch,
  Info,
  Loader2,
  Maximize2,
  Pin,
  Terminal as TermIcon,
  Wrench,
} from "lucide-react";
import type { Chat, ChatItem } from "@shared/types";
import { api, cn } from "@/lib/utils";
import { ChecklistCard } from "./ChecklistCard";
import { PermissionCard } from "./PermissionCard";
import { TurnUsage } from "./ContextInspector";
import { bus } from "@/lib/bus";
import { imageContextMenu } from "./attachments";
import { useApp } from "@/store/app";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Markdown } from "./Markdown";
import { CollapsedProse } from "./CollapsedProse";
import { PlanCard, QuestionsCard } from "./QuestionsCard";
import {
  agentStats,
  childrenIndex,
  thinkingIndex,
  StatusDot,
  useNow,
  type ToolItem,
} from "./AgentMap";

function CopyButton({
  text,
  label = "Copy",
}: {
  text: string;
  label?: string;
}) {
  const [done, setDone] = useState(false);
  return (
    <button
      className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
      onClick={(e) => {
        e.stopPropagation();
        void navigator.clipboard.writeText(text);
        setDone(true);
        setTimeout(() => setDone(false), 1500);
      }}
    >
      {done ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
      {done ? "Copied" : label}
    </button>
  );
}

async function branchFrom(chatId: string, itemId: string, spaceId: string) {
  try {
    const chat = await api.agent.branch(chatId, itemId);
    useApp.setState((s) => ({ chats: { ...s.chats, [chat.id]: chat } }));
    void useApp.getState().loadChats(chat.projectRoot);
    useApp.getState().updateSpace(spaceId, { activeChatId: chat.id });
  } catch (e) {
    useApp.getState().toast(`Branch failed: ${(e as Error).message}`, "error");
  }
}

/** Hover toolbar for user/assistant messages. */
/** The whole answer to one question: every item after the user message up to the next one. */
function turnOf(items: ChatItem[], itemId: string): ChatItem[] {
  const i = items.findIndex((x) => x.id === itemId);
  if (i < 0) return [];
  let start = i;
  while (start > 0 && items[start - 1].kind !== "user") start--;
  let end = i + 1;
  while (end < items.length && items[end].kind !== "user") end++;
  return items.slice(start, end);
}

function turnText(items: ChatItem[]): string {
  return items
    .map((i) => {
      if (i.kind === "assistant") return i.text;
      if (i.kind === "tool") {
        if (i.parentId) return "";
        const s = toolSummary(i.name, i.input);
        return `▸ ${i.name}${s.text ? `: ${s.text}` : ""}${i.isError ? " (error)" : ""}`;
      }
      if (i.kind === "system") return `⚠ ${i.text}`;
      if (i.kind === "checklist")
        return `☑ ${i.checklist.label}: ${i.checklist.steps.map((st) => `${st.title} (${st.status})`).join(", ")}`;
      return "";
    })
    .filter(Boolean)
    .join("\n\n");
}

function MessageActions({
  text,
  chatId,
  itemId,
  spaceId,
  align = "left",
  openable,
  turn,
}: {
  text: string;
  chatId: string;
  itemId: string;
  spaceId: string;
  align?: "left" | "right";
  openable?: boolean;
  turn?: ChatItem[];
}) {
  const [open, setOpen] = useState(false);
  const branch = () => void branchFrom(chatId, itemId, spaceId);
  return (
    <div
      className={cn(
        "flex h-6 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100",
        align === "right" && "justify-end",
      )}
    >
      <CopyButton text={text} />
      {openable && (
        <button
          className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
          onClick={() => setOpen(true)}
        >
          <Maximize2 className="h-3 w-3" /> Open
        </button>
      )}
      <button
        className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
        onClick={branch}
      >
        <GitBranch className="h-3 w-3" /> Branch from here
      </button>
      {openable && (
        <ResponseViewer
          open={open}
          onOpenChange={setOpen}
          text={text}
          turn={turn}
          spaceId={spaceId}
          onBranch={() => (setOpen(false), branch())}
        />
      )}
    </div>
  );
}

/** Full-size, scrollable view of one model response: rendered markdown or the exact raw text. */
function ResponseViewer({
  open,
  onOpenChange,
  text: single,
  turn,
  spaceId,
  onBranch,
}: {
  open: boolean;
  onOpenChange(o: boolean): void;
  text: string;
  turn?: ChatItem[];
  spaceId: string;
  onBranch(): void;
}) {
  const [raw, setRaw] = useState(false);
  // The whole flow of the answer (tool calls, sub-agents, all replies), not only this reply.
  const items = turn && turn.length ? turn : null;
  const text = items ? turnText(items) : single;
  const kids = useMemo(() => childrenIndex(items ?? []), [items]);
  const ids = useMemo(() => new Set((items ?? []).map((i) => i.id)), [items]);
  const steps = items
    ? items.filter((i) => i.kind === "tool" && !i.parentId).length
    : 0;
  const words = (text ?? '').trim() ? text.trim().split(/\s+/).length : 0;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex h-[85vh] w-[min(1000px,92vw)] flex-col p-0">
        <div className="flex shrink-0 items-center gap-2 border-b border-border px-4 py-2.5">
          <DialogTitle className="text-[13px] font-semibold">
            {items ? "Full answer" : "Model response"}
          </DialogTitle>
          <span className="text-[11px] text-muted-foreground">
            {items ? `${steps} step${steps === 1 ? "" : "s"} · ` : ""}
            {text.length.toLocaleString()} chars · {words.toLocaleString()}{" "}
            words
          </span>
          <div className="ml-4 flex rounded-md border border-border p-0.5 text-[12px]">
            {(["Rendered", "Raw"] as const).map((l) => (
              <button
                key={l}
                className={cn(
                  "rounded px-2 py-0.5",
                  (l === "Raw") === raw
                    ? "bg-accent text-foreground"
                    : "text-muted-foreground hover:text-foreground",
                )}
                onClick={() => setRaw(l === "Raw")}
              >
                {l}
              </button>
            ))}
          </div>
        </div>
        <div className="min-h-0 flex-1 overflow-auto px-6 py-4 text-[14px]">
          {raw ? (
            <pre className="selectable whitespace-pre-wrap break-words font-mono text-[12.5px] leading-relaxed">
              {text}
            </pre>
          ) : items ? (
            <div className="space-y-3">
              {items.map((i) => {
                if (i.kind === "assistant")
                  return <Markdown key={i.id} text={i.text} />;
                if (i.kind === "tool")
                  return i.parentId && ids.has(i.parentId) ? null : (
                    <ToolCard
                      key={i.id}
                      item={i}
                      spaceId={spaceId}
                      kids={kids}
                    />
                  );
                if (i.kind === "system")
                  return (
                    <div
                      key={i.id}
                      className={cn(
                        "rounded-md px-2 py-1.5 text-[12px]",
                        i.level === "error"
                          ? "bg-destructive/10 text-destructive"
                          : "text-muted-foreground",
                      )}
                    >
                      {i.text}
                    </div>
                  );
                return null;
              })}
            </div>
          ) : (
            <Markdown text={text} />
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2 border-t border-border px-4 py-2.5">
          <CopyButton text={text} />
          <button
            className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground"
            onClick={onBranch}
          >
            <GitBranch className="h-3 w-3" /> Branch from here
          </button>
          <div className="flex-1" />
          <span className="text-[11px] text-muted-foreground">
            Esc to close
          </span>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function toolSummary(
  name: string,
  input: unknown,
): { icon: JSX.Element; text: string; file?: string } {
  const i = (input ?? {}) as Record<string, unknown>;
  if (name === "Bash")
    return {
      icon: <TermIcon className="h-3.5 w-3.5" />,
      text: String(i.command ?? ""),
    };
  const file = (i.file_path ?? i.path ?? i.notebook_path) as string | undefined;
  if (file)
    return { icon: <FileText className="h-3.5 w-3.5" />, text: file, file };
  if (i.pattern)
    return {
      icon: <Wrench className="h-3.5 w-3.5" />,
      text: String(i.pattern),
    };
  if (i.description)
    return {
      icon: <Wrench className="h-3.5 w-3.5" />,
      text: String(i.description),
    };
  return { icon: <Wrench className="h-3.5 w-3.5" />, text: "" };
}

type ThinkingItem = Extract<ChatItem, { kind: "thinking" }>;
/** Sub-agent thinking blocks by parent Task item id (provided by ChatView). */
const ThoughtsCtx = createContext<Map<string, ThinkingItem[]>>(new Map());

/** Collapsible reasoning block (lead or sub-agent). */
function ThinkingBlock({ item }: { item: ThinkingItem }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="text-[12px] text-muted-foreground">
      <button
        className="flex items-center gap-1 hover:text-foreground"
        onClick={() => setOpen(!open)}
      >
        <ChevronRight
          className={cn("h-3.5 w-3.5 shrink-0 transition-transform", open && "rotate-90")}
        />
        <span className="italic">Thinking</span>
        {!open && (
          <span className="ml-1 truncate opacity-70">
            {(item.text ?? '').trim().split("\n")[0].slice(0, 120)}
          </span>
        )}
      </button>
      {open && (
        <div className="selectable mt-1 whitespace-pre-wrap border-l-2 border-border pl-2 italic">
          {item.text}
        </div>
      )}
    </div>
  );
}

/** Task/Agent card: header with sub-agent info, collapsible list of its own tool calls (nested further). */
function AgentCard({
  item,
  spaceId,
  kids,
}: {
  item: ToolItem;
  spaceId: string;
  kids: Map<string, ToolItem[]>;
}) {
  const a = item.agent!;
  const [open, setOpen] = useState(a.status === "running");
  const [showIo, setShowIo] = useState(false);
  const now = useNow(a.status === "running");
  const children = kids.get(item.id) ?? [];
  const thoughts = useContext(ThoughtsCtx).get(item.id) ?? [];
  const flow: (ToolItem | ThinkingItem)[] = [...children, ...thoughts].sort(
    (x, y) => x.ts - y.ts,
  );
  useEffect(() => {
    if (a.status !== "running") setOpen(false);
  }, [a.status]);
  return (
    <div
      className={cn(
        "rounded-md border text-[12px]",
        a.status === "error" ? "border-destructive/40" : "border-border",
      )}
    >
      <div
        className="flex cursor-default items-center gap-1.5 px-2 py-1"
        onClick={() => setOpen(!open)}
      >
        <ChevronRight
          className={cn(
            "h-3.5 w-3.5 shrink-0 transition-transform",
            open && "rotate-90",
          )}
        />
        <StatusDot status={a.status} />
        <span className="truncate font-medium">
          {a.description || item.name}
        </span>
        <Badge variant="outline" className="shrink-0">
          {a.type}
        </Badge>
        <span className="ml-auto shrink-0 text-[11px] text-muted-foreground">
          {children.length} tools · {agentStats(a, now)}
        </span>
        <button
          className="shrink-0 text-[11px] text-muted-foreground hover:text-foreground"
          onClick={(e) => {
            e.stopPropagation();
            bus.emit("openAgentMap", { spaceId, itemId: item.id });
          }}
        >
          Details
        </button>
      </div>
      {open && (
        <div className="space-y-1 border-t border-border p-1.5 pl-2">
          <button
            className="text-[11px] text-muted-foreground hover:text-foreground"
            onClick={() => setShowIo(!showIo)}
          >
            {showIo ? "hide prompt/result" : "show prompt/result"}
          </button>
          {showIo && (
            <div className="selectable space-y-1">
              <pre className="max-h-48 overflow-auto whitespace-pre-wrap font-mono text-[11px] text-muted-foreground">
                {String(
                  ((item.input ?? {}) as Record<string, unknown>).prompt ?? "",
                )}
              </pre>
              {item.result !== undefined && (
                <pre className="max-h-72 overflow-auto whitespace-pre-wrap border-t border-border pt-1 font-mono text-[11px]">
                  {item.result || "(empty)"}
                </pre>
              )}
            </div>
          )}
          <div className="space-y-1 border-l-2 border-border pl-2">
            {children.length === 0 && (
              <div className="text-[11px] text-muted-foreground">
                {a.status === "running" ? "Starting…" : "No tool calls"}
              </div>
            )}
            {flow.map((c) =>
              c.kind === "thinking" ? (
                <ThinkingBlock key={c.id} item={c} />
              ) : (
                <ToolCard key={c.id} item={c} spaceId={spaceId} kids={kids} />
              ),
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** Status dot of a tool call: pulsing while it runs, green when done, red on error. */
function ToolDot({ state }: { state: "running" | "done" | "error" }) {
  return (
    <span className="relative flex h-2 w-2 shrink-0" title={state}>
      {state === "running" && (
        <span className="absolute inset-0 animate-ping rounded-full bg-success opacity-60" />
      )}
      <span
        className={cn(
          "relative h-2 w-2 rounded-full",
          state === "error" ? "bg-destructive" : "bg-success",
        )}
      />
    </span>
  );
}

/** What goes into the IN box: the command, the file, the pattern… — not raw JSON. */
function toolInput(
  name: string,
  input: unknown,
): { text: string; file?: string; note?: string } {
  const i = (input ?? {}) as Record<string, unknown>;
  const str = (v: unknown) =>
    typeof v === "string" ? v : v === undefined ? "" : JSON.stringify(v);
  if (name === "Bash")
    return { text: str(i.command), note: str(i.description) };
  const file = (i.file_path ?? i.notebook_path) as string | undefined;
  if (name === "Read" && file)
    return { text: file + (i.offset ? `:${i.offset}` : ""), file };
  if ((name === "Edit" || name === "MultiEdit") && file)
    return {
      text: file,
      file,
      note: i.replace_all ? "replace all" : undefined,
    };
  if (name === "Write" && file)
    return {
      text: file,
      file,
      note: `${str(i.content).split("\n").length} lines`,
    };
  if (name === "Grep" || name === "Glob")
    return {
      text: [
        str(i.pattern),
        i.path ? `in ${str(i.path)}` : "",
        i.glob ? `(${str(i.glob)})` : "",
      ]
        .filter(Boolean)
        .join(" "),
    };
  if (name === "WebFetch" || name === "WebSearch")
    return {
      text: str(i.url ?? i.query),
      note: str(i.prompt).slice(0, 80) || undefined,
    };
  if (file) return { text: file, file };
  const entries = Object.entries(i).filter(
    ([, v]) => v !== undefined && v !== "",
  );
  return { text: entries.map(([k, v]) => `${k}: ${str(v)}`).join("\n") };
}

/** Tool output shows only its beginning until expanded. */
const OUT_LINES = 3;
const OUT_CHARS = 280;

/** Hover text for the model that issued a tool call: its role in the chat. */
function modelRole(model: string): string {
  if (/opus/i.test(model)) return "Heavy · orchestrator";
  if (/sonnet/i.test(model)) return "Mid · implementer / reviewer";
  if (/haiku/i.test(model)) return "Light · helper";
  return "Executor (OpenCode or other provider)";
}

function ToolCard({
  item,
  spaceId,
  kids,
  plan,
  latestPlan,
  planPinned,
}: {
  item: ToolItem;
  spaceId: string;
  kids: Map<string, ToolItem[]>;
  /** Set when this call is a plan version (see planVersions). */
  plan?: PlanVersion;
  latestPlan?: boolean;
  /** Plan mode shows the latest plan in its own area; the feed keeps a one-line note. */
  planPinned?: boolean;
}) {
  const [inOpen, setInOpen] = useState(false);
  const [outOpen, setOutOpen] = useState(false);
  if (item.agent)
    return <AgentCard item={item} spaceId={spaceId} kids={kids} />;
  if (item.name === "AskUserQuestion")
    return <QuestionsCard item={item} spaceId={spaceId} />;
  if (plan && latestPlan && planPinned)
    return <div className="px-1 text-[12px] text-muted-foreground">Plan updated (shown above)</div>;
  if (plan)
    return <PlanCard version={plan} spaceId={spaceId} isLatest={!!latestPlan} />;
  const pending = item.result === undefined;
  const inp = toolInput(item.name, item.input);
  const outLines = (item.result ?? "").replace(/\s+$/, "").split("\n");
  const outLong =
    outLines.length > OUT_LINES || (item.result?.length ?? 0) > OUT_CHARS;
  const out =
    outOpen || !outLong
      ? (item.result ?? "")
      : outLines.slice(0, OUT_LINES).join("\n").slice(0, OUT_CHARS) + " …";
  return (
    <div className="text-[12px]">
      <div className="flex items-center gap-2 py-0.5">
        <ToolDot
          state={pending ? "running" : item.isError ? "error" : "done"}
        />
        <span className="font-semibold">{item.name}</span>
        {item.model && (
          <span className="text-[11px] text-muted-foreground" title={modelRole(item.model)}>
            · {item.model}
          </span>
        )}
        {inp.note && (
          <span className="truncate text-muted-foreground">{inp.note}</span>
        )}
      </div>
      <div
        className={cn(
          "selectable ml-4 mt-1 overflow-hidden rounded-md border font-mono text-[11.5px]",
          item.isError ? "border-destructive/40" : "border-border",
        )}
      >
        <div className="flex gap-3 px-2.5 py-1.5">
          <span className="w-7 shrink-0 select-none text-muted-foreground">
            IN
          </span>
          <pre
            className={cn(
              "min-w-0 flex-1 cursor-default whitespace-pre-wrap break-all",
              !inOpen && "line-clamp-3",
              inp.file && "hover:text-primary hover:underline",
            )}
            onClick={() =>
              inp.file
                ? bus.emit("reveal", { spaceId, path: inp.file, line: 1 })
                : setInOpen(!inOpen)
            }
            title={inp.file ? "Open file" : inOpen ? "Collapse" : "Expand"}
          >
            {inp.text || item.name}
          </pre>
        </div>
        <div className="flex gap-3 border-t border-border bg-background/40 px-2.5 py-1.5">
          <span
            className={cn(
              "w-7 shrink-0 select-none",
              item.isError ? "text-destructive" : "text-muted-foreground",
            )}
          >
            {item.isError ? "ERR" : "OUT"}
          </span>
          {pending ? (
            <span className="flex items-center gap-1.5 text-muted-foreground">
              <Loader2 className="h-3 w-3 animate-spin" /> running…
            </span>
          ) : (
            <div className="min-w-0 flex-1">
              <pre
                className={cn(
                  "max-h-[60vh] overflow-auto whitespace-pre-wrap break-words",
                  item.isError && "text-destructive",
                )}
              >
                {out || "(empty)"}
              </pre>
              <div className="mt-1 flex gap-3 font-sans text-[11px] text-muted-foreground">
                {outLong && (
                  <button
                    className="hover:text-foreground"
                    onClick={() => setOutOpen(!outOpen)}
                  >
                    {outOpen
                      ? "Show less"
                      : `Show all ${outLines.length} lines`}
                  </button>
                )}
                {item.result && <CopyButton text={item.result} />}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function UserMessage({
  item,
  roomy,
  chatId,
  spaceId,
}: {
  item: Extract<ChatItem, { kind: "user" }>;
  roomy?: boolean;
  chatId: string;
  spaceId: string;
}) {
  const actions = (
    <MessageActions
      text={item.text ?? ''}
      chatId={chatId}
      itemId={item.id}
      spaceId={spaceId}
      align="right"
    />
  );
  const modes = useApp((s) => s.modes);
  const [showSent, setShowSent] = useState(false);
  const mode = modes.find((m) => m.id === item.modeId);
  const label = `${mode?.label ?? item.modeId} Mode`;
  const ModeIcon = modeIcon(mode);
  const time = new Date(item.ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  // Quiet meta line: mode (icon + name) · time, no boxed badge.
  const meta = (
    <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground" title={`Sent in ${label}`}>
      <ModeIcon className="h-3 w-3" />
      <span className="font-medium">{label}</span>
    </span>
  );
  const sentPrompt = sentPromptOf(item);
  const wrapped = sentPrompt.trim() !== (item.text ?? '').trim();
  // Attachments go above the text, in both layouts.
  const chips = item.attachments?.length ? (
          <div className="mb-1.5 flex flex-wrap gap-1.5">
            {item.attachments.map((a) => (
              <span
                key={a.path}
                title={a.kind === "image" ? "Open image" : a.path}
                onClick={() =>
                  a.kind === "image" &&
                  bus.emit("previewImage", {
                    spaceId,
                    path: a.path,
                    name: a.name,
                  })
                }
                onContextMenu={(e) =>
                  a.kind === "image" && imageContextMenu(e, { path: a.path })
                }
                className={cn(
                  "flex items-center gap-1 rounded-md border border-border bg-panel px-1.5 py-0.5 text-[11px]",
                  a.kind === "image" && "cursor-pointer hover:border-primary",
                )}
              >
                {a.kind === "image" ? "🖼" : "📄"}{" "}
                <span className="max-w-[160px] truncate">{a.name}</span>
                <span className="text-muted-foreground">
                  {a.width
                    ? `${a.width}×${a.height}`
                    : `${Math.max(1, Math.round(a.size / 1024))} kB`}
                </span>
              </span>
            ))}
          </div>
        ) : null;
  if (roomy)
    return (
      <div className="group flex flex-col items-end gap-1 pt-2">
        <div className="flex items-center gap-1.5 px-1 text-[11px] text-muted-foreground">
          {meta}
          <span>·</span>
          <span className="tabular-nums">{time}</span>
        </div>
        {chips}
        <div className="selectable max-w-[80%] whitespace-pre-wrap rounded-2xl bg-accent px-4 py-2.5">
          {showSent ? sentPrompt : item.text ?? ''}
        </div>
        {wrapped && (
          <button
            className="text-[11px] text-muted-foreground hover:text-foreground"
            onClick={() => setShowSent(!showSent)}
          >
            {showSent ? "hide wrapper" : "show sent request"}
          </button>
        )}
        {actions}
      </div>
    );
  return (
    <div className="group">
      <div className="rounded-lg bg-accent/60 px-3 py-2">
        <div className="mb-1 flex items-center gap-2">
          {meta}
          {wrapped && (
            <button
              className="text-[11px] text-muted-foreground hover:text-foreground"
              onClick={() => setShowSent(!showSent)}
            >
              {showSent ? "hide wrapper" : "show sent request"}
            </button>
          )}
        </div>
        {chips}
        <div className="selectable whitespace-pre-wrap">
          {showSent ? sentPrompt : item.text ?? ''}
        </div>
      </div>
      {actions}
    </div>
  );
}

export function ChatView({
  chat,
  spaceId,
  roomy,
  planPinned,
}: {
  chat: Chat;
  spaceId: string;
  roomy?: boolean;
  planPinned?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const pinUntil = useRef(0);
  // Between Send and the agent's first output: the message was just sent (the backend has not
  // answered) or the last item is still the user's own message.
  const sending = useApp((s) => !!s.sending[chat.id]);
  const preparing = sending || chat.items[chat.items.length - 1]?.kind === "user";
  // Jump to a message picked in Chat history → This chat.
  useEffect(
    () =>
      bus.on("scrollToItem", (p) => {
        if (p.spaceId !== spaceId) return;
        // The target may be in the collapsed part: render everything, then scroll to it.
        setShowAll(true);
        const go = () =>
          requestAnimationFrame(() => {
            const el = ref.current?.querySelector<HTMLElement>(
              `[data-item-id="${p.itemId as string}"]`,
            );
            if (!el) return;
            stick.current = false;
            el.scrollIntoView({ block: "center", behavior: "smooth" });
            el.classList.add("animate-title-flash");
            setTimeout(() => el.classList.remove("animate-title-flash"), 1300);
          });
        go();
      }),
    [spaceId],
  );
  // After sending: follow the chat to the bottom again (Settings → General).
  useEffect(
    () =>
      bus.on("chatSent", (p) => {
        if (p.spaceId !== spaceId && p.chatId !== chat.id) return;
        // Instant jump + a short window where scroll events can't turn following off: a smooth
        // scroll used to fire onScroll mid-way, unstick the chat, and the new message got missed.
        stick.current = true;
        pinUntil.current = Date.now() + 1500;
        const el = ref.current;
        if (el) el.scrollTop = el.scrollHeight;
      }),
    [spaceId, chat.id],
  );
  const kids = useMemo(() => childrenIndex(chat.items), [chat.items]);
  const thoughts = useMemo(() => thinkingIndex(chat.items), [chat.items]);
  // Plan versions (one per finished turn that changed the plan); the newest asks for approval.
  const plans = useMemo(() => {
    const v = planVersions(chat.items, chat.status !== "running");
    return { byId: new Map(v.map((x) => [x.id, x])), latest: v[v.length - 1]?.id };
  }, [chat.items, chat.status]);
  const ids = useMemo(() => new Set(chat.items.map((i) => i.id)), [chat.items]);
  // Only the last turns are mounted: a long chat with tool cards is thousands of DOM nodes, and
  // every space stays mounted. The full history is already in the store, so older items can be
  // brought back on demand.
  const [showAll, setShowAll] = useState(false);
  const from = useMemo(() => {
    const KEEP = 14;
    if (showAll || chat.items.length <= KEEP) return 0;
    let i = chat.items.length - KEEP;
    // Cut on a user message so a turn and its tool cards are never split in half.
    while (i > 0 && chat.items[i].kind !== "user") i--;
    return i;
  }, [chat.items, showAll]);
  const shown = from > 0 ? chat.items.slice(from) : chat.items;
  // Plan turns: the user message was sent in plan mode, or the turn produced a plan version.
  const planTurn = useMemo(() => {
    const ids = new Set<string>();
    let start = 0;
    const flush = (end: number) => {
      const turn = chat.items.slice(start, end);
      const isPlan =
        !!chat.plan &&
        turn.some(
          (x) => (x.kind === "user" && x.modeId === "plan") || plans.byId.has(x.id),
        );
      if (isPlan) turn.forEach((x) => ids.add(x.id));
    };
    chat.items.forEach((x, i) => {
      if (x.kind === "user" && i > start) {
        flush(i);
        start = i;
      }
    });
    flush(chat.items.length);
    return ids;
  }, [chat.items, chat.plan, plans]);
  const planCount = chat.plan?.items?.length ?? 0;
  // Tool noise in plan turns: consecutive plain tool calls go into one closed details block.
  const noise = useMemo(() => {
    const heads = new Map<string, ToolItem[]>();
    const skip = new Set<string>();
    let run: ToolItem[] | null = null;
    for (const it of shown) {
      const plain =
        it.kind === "tool" &&
        planTurn.has(it.id) &&
        !(it.parentId && ids.has(it.parentId)) &&
        !plans.byId.has(it.id) &&
        it.name !== "AskUserQuestion";
      if (plain) {
        if (!run) {
          run = [];
          heads.set(it.id, run);
        } else skip.add(it.id);
        run.push(it as ToolItem);
      } else if (!(it.kind === "tool" && it.parentId && ids.has(it.parentId))) run = null;
    }
    return { heads, skip };
  }, [shown, planTurn, plans, ids]);
  const restoreScroll = useRef<{ h: number; top: number } | null>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    const r = restoreScroll.current;
    if (!el || !r) return;
    restoreScroll.current = null;
    el.scrollTop = r.top + (el.scrollHeight - r.h);
  }, [showAll]);

  useEffect(() => {
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
    // Only on mount: the view never moves by itself (send / buttons scroll explicitly).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Follow the agent: while the user sits at the bottom (stick), new output keeps the view there.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const follow = () => {
      if (stick.current) el.scrollTop = el.scrollHeight;
    };
    // Only new output moves the view; resizes (e.g. the composer growing while typing) never do.
    follow();
  }, [chat.items]);

  // The composer growing/shrinking resizes this container: keep the bottom when following,
  // otherwise keep scrollTop exactly where the user left it.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    let h = el.clientHeight;
    let top = el.scrollTop;
    const onScroll = () => {
      top = el.scrollTop;
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    const ro = new ResizeObserver(() => {
      if (el.clientHeight === h) return;
      h = el.clientHeight;
      if (stick.current) el.scrollTop = el.scrollHeight;
      else el.scrollTop = top;
    });
    ro.observe(el);
    return () => {
      el.removeEventListener("scroll", onScroll);
      ro.disconnect();
    };
  }, []);

  /**
   * Step between the user's own messages from where the view is now. "Current" is the last of
   * them at (or just above) the top edge, so ↑ and ↓ always move exactly one message. ↓ with no
   * next message follows the end of the output (the running answer, if any) instead.
   */
  const jump = (dir: -1 | 1) => {
    const el = ref.current;
    if (!el) return;
    const top = el.getBoundingClientRect().top;
    const users = [...el.querySelectorAll<HTMLElement>("[data-user-msg]")];
    let cur = -1;
    users.forEach((n, i) => {
      if (n.getBoundingClientRect().top - top <= 10) cur = i;
    });
    // ↑ from the middle of a message goes to that message's start, not past it.
    const inside = cur >= 0 && users[cur].getBoundingClientRect().top - top < 0;
    const next = dir === -1 && inside ? cur : cur + dir;
    if (next < 0) return;
    if (next >= users.length) {
      stick.current = true;
      el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
      return;
    }
    const y = users[next].getBoundingClientRect().top - top;
    stick.current = false;
    el.scrollTo({ top: el.scrollTop + y - 8, behavior: "smooth" });
  };
  const navBtn =
    "flex h-7 w-7 items-center justify-center rounded-full border border-border bg-panel text-muted-foreground shadow-md hover:bg-accent hover:text-foreground";

  return (
    <ThoughtsCtx.Provider value={thoughts}>
    <div className="relative flex min-h-0 flex-1 flex-col">
      {chat.items.some((i) => i.kind === "user") && (
        <div className="absolute bottom-3 right-4 z-10 flex flex-col gap-1">
          <button
            title="Previous message"
            className={navBtn}
            onClick={() => jump(-1)}
          >
            <ArrowUp className="h-3.5 w-3.5" />
          </button>
          <button
            title="Next message"
            className={navBtn}
            onClick={() => jump(1)}
          >
            <ArrowDown className="h-3.5 w-3.5" />
          </button>
        </div>
      )}
      <div
        ref={ref}
        className={cn(
          "min-h-0 flex-1 overflow-y-auto",
          roomy
            ? "space-y-4 px-8 py-6 text-[15px] leading-7"
            : "space-y-2.5 px-3 py-3",
        )}
        onWheel={(e) => {
          // The user scrolled up on purpose: stop following, even inside the post-send pin window.
          if (e.deltaY < 0) {
            stick.current = false;
            pinUntil.current = 0;
          }
        }}
        onScroll={(e) => {
          const el = e.currentTarget;
          if (Date.now() < pinUntil.current) return;
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
        }}
      >
        {chat.items.length === 0 && (
          <div className="pt-16 text-center text-muted-foreground">
            Pick a mode, describe the task and press ⏎.
            <br />
            <span className="text-xs">⇧⏎ newline · ↑ history · / commands</span>
          </div>
        )}
        {from > 0 && (
          <button
            onClick={() => {
              // Keep the view where it is: older messages appear above, the user scrolls up by hand.
              const el = ref.current;
              if (el) restoreScroll.current = { h: el.scrollHeight, top: el.scrollTop };
              stick.current = false;
              pinUntil.current = 0;
              setShowAll(true);
            }}
            className="mx-auto block rounded-md border border-border px-3 py-1 text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
          >
            Show earlier messages ({from})
          </button>
        )}
        {shown.map((item) => {
          switch (item.kind) {
            case "user":
              return (
                <div
                  key={item.id}
                  data-item-id={item.id}
                  data-user-msg
                  className="rounded-lg"
                >
                  <UserMessage
                    item={item}
                    roomy={roomy}
                    chatId={chat.id}
                    spaceId={spaceId}
                  />
                  <TurnUsage chat={chat} itemId={item.id} text={item.text} />
                </div>
              );
            case "assistant": {
              // In agent-only view, label the first answer after each user message with the model.
              const idx = chat.items.indexOf(item);
              const prev = chat.items
                .slice(0, idx)
                .reverse()
                .find((x) => x.kind === "user" || x.kind === "assistant");
              const showModel =
                roomy && prev?.kind === "user" && chat.context?.model;
              return (
                <div key={item.id} className="group px-1">
                  {showModel && (
                    <div className="mb-1.5 text-[12px] text-muted-foreground">
                      {chat.context!.model}
                    </div>
                  )}
                  {planTurn.has(item.id) ? (
                    <CollapsedProse count={planCount}>
                      <Markdown text={item.text} />
                    </CollapsedProse>
                  ) : (
                    <Markdown text={item.text} />
                  )}
                  {/## evidence report/i.test(item.text) && (
                    <EvidenceReport items={parseEvidence(item.text)} />
                  )}
                  <MessageActions
                    text={item.text}
                    chatId={chat.id}
                    itemId={item.id}
                    spaceId={spaceId}
                    openable
                    turn={turnOf(chat.items, item.id)}
                  />
                </div>
              );
            }
            case "thinking":
              // Sub-agent thinking is rendered inside its Task card.
              if (item.parentId && ids.has(item.parentId)) return null;
              return (
                <div key={item.id} className="px-1">
                  <ThinkingBlock item={item} />
                </div>
              );
            case "tool":
              // Sub-agent calls are rendered inside their parent Task card.
              if (item.parentId && ids.has(item.parentId)) return null;
              if (noise.skip.has(item.id)) return null;
              if (noise.heads.has(item.id)) {
                const run = noise.heads.get(item.id)!;
                return (
                  <details key={item.id} className="px-1 text-[12px] text-muted-foreground">
                    <summary className="cursor-pointer hover:text-foreground">
                      {run.length} tool call{run.length === 1 ? "" : "s"}
                    </summary>
                    <div className="mt-1 space-y-1 text-foreground">
                      {run.map((t) => (
                        <ToolCard key={t.id} item={t} spaceId={spaceId} kids={kids} />
                      ))}
                    </div>
                  </details>
                );
              }
              return (
                <ToolCard
                  key={item.id}
                  item={item}
                  spaceId={spaceId}
                  kids={kids}
                  plan={plans.byId.get(item.id)}
                  latestPlan={plans.latest === item.id}
                  planPinned={planPinned}
                />
              );
            case "permission":
              return <PermissionCard key={item.id} chatId={chat.id} itemId={item.id} ask={item.permission} />;
            case "checklist":
              return <ChecklistCard key={item.id} chatId={chat.id} state={item.checklist} />;
            case "system":
              if (item.level === "handover" && item.chatLink) {
                const link = item.chatLink;
                return (
                  <div key={item.id} className="flex items-center gap-2 rounded-md border border-border px-2.5 py-1.5 text-[12px] text-muted-foreground">
                    <span className="min-w-0 flex-1">{item.text}</span>
                    <Button size="sm" variant="outline" onClick={() => useApp.getState().updateSpace(spaceId, { activeChatId: link })}>
                      Open chat
                    </Button>
                  </div>
                );
              }
              {
                const hook = parseTestHook(item.text);
                if (hook) {
                  return (
                    <div key={item.id} className="px-1">
                      <TestHookBadge result={hook} />
                    </div>
                  );
                }
              }
              if (item.level === "review") return <ReviewBlock key={item.id} text={item.text} status={item.name} />;
              if (item.level === "handover") return <HandoverBlock key={item.id} text={item.text} meta={item.name} />;
              return (
                <div
                  key={item.id}
                  className={cn(
                    "flex items-start gap-1.5 rounded-md px-2 py-1.5 text-[12px]",
                    item.level === "error"
                      ? "bg-destructive/10 text-destructive"
                      : "text-muted-foreground",
                  )}
                >
                  {item.level === "error" ? (
                    <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  ) : (
                    <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  )}
                  {item.detail ? (
                    <Tip content={<span className="whitespace-pre-wrap">{item.detail}</span>} side="top">
                      <span className="selectable cursor-help whitespace-pre-wrap underline decoration-dotted underline-offset-2">{item.text}</span>
                    </Tip>
                  ) : (
                    <span className="selectable whitespace-pre-wrap">
                      {item.text}
                    </span>
                  )}
                  {item.integration && (
                    <button
                      className="ml-1 inline-flex items-center gap-1 rounded px-1.5 text-[11px] text-primary hover:bg-accent"
                      title="Keep connected in this chat"
                      onClick={() =>
                        void api.agent.pinIntegration(
                          chat.id,
                          item.integration!,
                          !(chat.pinnedIntegrations ?? []).includes(item.integration!),
                        )
                      }
                    >
                      <Pin className="h-3 w-3" />
                      {(chat.pinnedIntegrations ?? []).includes(item.integration)
                        ? "Pinned to this chat"
                        : "Pin to this chat"}
                    </button>
                  )}
                </div>
              );
          }
        })}
        {(chat.plan?.auto || chat.plan?.reviewing || (chat.plan?.armed && chat.plan.status === 'active') || chat.fixAuto) && (
          <div className="pt-1">
            <AutoModeChip chat={chat} roomy={roomy} />
          </div>
        )}
        {(chat.status === "running" || sending) && (
          <div className="flex items-center gap-2 px-1 text-muted-foreground">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {chat.phase === "checking corrections"
              ? "Checking corrections…"
              : chat.phase?.trim()
                ? `${chat.phase}…`
                : preparing
                  ? "Preparing for agent…"
                  : "Agent is working…"}
          </div>
        )}
      </div>
    </div>
    </ThoughtsCtx.Provider>
  );
}
