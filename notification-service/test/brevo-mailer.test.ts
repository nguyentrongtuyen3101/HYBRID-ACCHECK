import { createServer, type IncomingMessage } from "node:http";
import type { AddressInfo } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { BrevoMailer, parseAddress } from "../src/infrastructure/mail/mailers.js";
import type { EmailMessage } from "../src/domain/notification.js";

const log = { info() {}, warn() {}, error() {}, debug() {} } as never;

function fakeBrevo(status: number, reply: string) {
  const seen: { headers: IncomingMessage["headers"]; body: Record<string, unknown> }[] = [];
  const server = createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      seen.push({ headers: req.headers, body: JSON.parse(raw) });
      res.writeHead(status, { "content-type": "application/json" }).end(reply);
    });
  });
  return new Promise<{ url: string; seen: typeof seen; close: () => void }>((ok) =>
    server.listen(0, "127.0.0.1", () =>
      ok({ url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/v3/smtp/email`, seen, close: () => server.close() }),
    ),
  );
}

const msg = { to: "dev@example.test", template: "password_reset", data: { name: "A", resetUrl: "https://x.test/r" }, locale: "vi" } as unknown as EmailMessage;

describe("BrevoMailer", () => {
  let close = () => {};
  afterEach(() => close());

  it("splits a display-name address", () => {
    expect(parseAddress("ReqSentinel <bot@example.test>")).toEqual({ name: "ReqSentinel", email: "bot@example.test" });
    expect(parseAddress("bot@example.test")).toEqual({ email: "bot@example.test" });
  });

  it("posts the rendered email with the api key", async () => {
    const srv = await fakeBrevo(201, '{"messageId":"<m1>"}');
    close = srv.close;
    await new BrevoMailer("key-123", "ReqSentinel <bot@example.test>", log, srv.url).send(msg, "evt-1");
    expect(srv.seen).toHaveLength(1);
    const { headers, body } = srv.seen[0]!;
    expect(headers["api-key"]).toBe("key-123");
    expect(body.sender).toEqual({ name: "ReqSentinel", email: "bot@example.test" });
    expect(body.to).toEqual([{ email: "dev@example.test" }]);
    expect(typeof body.subject).toBe("string");
    expect(body.headers).toEqual({ "X-ReqSentinel-Event": "evt-1" });
  });

  it("throws on an API error so the event is retried", async () => {
    const srv = await fakeBrevo(401, '{"code":"unauthorized"}');
    close = srv.close;
    await expect(new BrevoMailer("bad", "bot@example.test", log, srv.url).send(msg, "evt-2")).rejects.toThrow(/401/);
  });
});
