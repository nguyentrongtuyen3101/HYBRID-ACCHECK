import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { GmailMailer } from "../src/infrastructure/mail/mailers.js";
import type { EmailMessage } from "../src/domain/notification.js";

const log = { info() {}, warn() {}, error() {}, debug() {} } as never;

interface Seen {
  path: string;
  auth?: string;
  body: string;
}

/** Giả Google: /token đổi refresh token lấy access token, /send nhận thư. sendStatus: mã trả về lần lượt cho /send. */
function fakeGoogle(sendStatus: number[] = [200]) {
  const seen: Seen[] = [];
  let tokens = 0;
  const server = createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      seen.push({ path: req.url ?? "", auth: req.headers.authorization, body: raw });
      if (req.url === "/token") {
        tokens++;
        res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ access_token: `at-${tokens}`, expires_in: 3599 }));
        return;
      }
      const status = sendStatus.shift() ?? 200;
      res.writeHead(status, { "content-type": "application/json" }).end(status === 200 ? '{"id":"g1"}' : '{"error":"x"}');
    });
  });
  return new Promise<{ base: string; seen: Seen[]; close: () => void }>((ok) =>
    server.listen(0, "127.0.0.1", () =>
      ok({ base: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, seen, close: () => server.close() }),
    ),
  );
}

const msg = { to: "dev@example.test", template: "password_reset", data: { name: "Ánh", resetUrl: "https://x.test/r" }, locale: "vi" } as unknown as EmailMessage;
const cfg = { clientId: "cid", clientSecret: "csecret", refreshToken: "rt-1", from: "ReqSentinel <bot@example.test>" };

describe("GmailMailer", () => {
  let close = () => {};
  afterEach(() => close());

  it("exchanges the refresh token and posts the MIME message as base64url", async () => {
    const g = await fakeGoogle();
    close = g.close;
    const mailer = new GmailMailer(cfg, log, { token: `${g.base}/token`, send: `${g.base}/send` });
    await mailer.send(msg, "evt-1");

    const token = g.seen.find((s) => s.path === "/token")!;
    const form = new URLSearchParams(token.body);
    expect(form.get("grant_type")).toBe("refresh_token");
    expect(form.get("refresh_token")).toBe("rt-1");
    expect(form.get("client_id")).toBe("cid");

    const send = g.seen.find((s) => s.path === "/send")!;
    expect(send.auth).toBe("Bearer at-1");
    const mime = Buffer.from((JSON.parse(send.body) as { raw: string }).raw, "base64url").toString("utf8");
    expect(mime).toMatch(/^From: ReqSentinel <bot@example\.test>/m);
    expect(mime).toMatch(/^To: dev@example\.test/m);
    expect(mime).toMatch(/^X-ReqSentinel-Event: evt-1/im); // tên header không phân biệt hoa thường
    expect(mime).toMatch(/^Subject: /m);
  });

  it("reuses the access token across sends", async () => {
    const g = await fakeGoogle([200, 200]);
    close = g.close;
    const mailer = new GmailMailer(cfg, log, { token: `${g.base}/token`, send: `${g.base}/send` });
    await mailer.send(msg, "evt-1");
    await mailer.send(msg, "evt-2");
    expect(g.seen.filter((s) => s.path === "/token")).toHaveLength(1);
  });

  it("refreshes once on 401, then throws on other errors so the event is retried", async () => {
    const g = await fakeGoogle([401, 200, 500]);
    close = g.close;
    const mailer = new GmailMailer(cfg, log, { token: `${g.base}/token`, send: `${g.base}/send` });
    await mailer.send(msg, "evt-1");
    expect(g.seen.filter((s) => s.path === "/send").map((s) => s.auth)).toEqual(["Bearer at-1", "Bearer at-2"]);
    await expect(mailer.send(msg, "evt-2")).rejects.toThrow(/Gmail API 500/);
  });
});
