// managed-by: shendu -- do not edit; shendu init rewrites this file.
// Translates pi lifecycle events into Shendu standard events.
import { spawn } from "node:child_process";

const SHENDU = {{SHENDU_EXECUTABLE}};
const AGENT = {{PI_AGENT}};

type Ctx = { cwd: string; sessionManager: { getSessionId(): string } };

function report(event: string, payload: Record<string, unknown>): void {
  try {
    const child = spawn(SHENDU, ["hook", "pi", "--agent", AGENT, "--event", event], {
      stdio: ["pipe", "ignore", "ignore"],
    });
    child.on("error", () => {});
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify(payload));
  } catch {
    // Never break the host session because reporting failed.
  }
}

function session(ctx: Ctx) {
  return { session_id: ctx.sessionManager.getSessionId(), cwd: ctx.cwd };
}

function text(message: unknown): string {
  const content = (message as { content?: unknown })?.content;
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .filter((item) => item && typeof item === "object" && (item as { type?: string }).type === "text")
    .map((item) => String((item as { text?: unknown }).text ?? ""))
    .join("\n");
}

export default function (pi: any) {
  pi.on("session_start", async (_event: unknown, ctx: Ctx) => {
    report("session.started", session(ctx));
  });
  pi.on("input", async (event: { text?: string }, ctx: Ctx) => {
    report("turn.started", { ...session(ctx), prompt: String(event?.text ?? "") });
  });
  pi.on("turn_end", async (event: { message?: unknown }, ctx: Ctx) => {
    report("turn.completed", { ...session(ctx), last_assistant_message: text(event?.message) });
  });
  pi.on("session_shutdown", async (_event: unknown, ctx: Ctx) => {
    report("session.ended", session(ctx));
  });
}
