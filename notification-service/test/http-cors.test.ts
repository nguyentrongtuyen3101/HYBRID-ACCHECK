import { test, expect } from "vitest";
import { createServer } from "node:http";
import { createHttpApp } from "../src/infrastructure/http/app.js";
test("CORS chỉ trả header cho origin được phép", async () => {
  const log: any = { info() {}, warn() {}, error() {} };
  const app = createHttpApp({} as any, { verify: () => null } as any, async () => ({ ok: true }), log, ["https://x.vercel.app"]);
  const srv = createServer(app).listen(0);
  const port = (srv.address() as any).port;
  const pre = await fetch(`http://127.0.0.1:${port}/api/notifications`, { method: "OPTIONS", headers: { Origin: "https://x.vercel.app" } });
  expect(pre.status).toBe(204);
  expect(pre.headers.get("access-control-allow-origin")).toBe("https://x.vercel.app");
  const bad = await fetch(`http://127.0.0.1:${port}/health`, { headers: { Origin: "https://evil.com" } });
  expect(bad.headers.get("access-control-allow-origin")).toBeNull();
  srv.close();
});
