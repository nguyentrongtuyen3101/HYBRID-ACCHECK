#!/usr/bin/env node
// Lấy refresh token Gmail API (quyền gmail.send) cho notification-service, không in token ra màn hình.
//
//   node notification-service/scripts/gmail-token.mjs [file-env-đích]
//
// - Client OAuth: GMAIL_CLIENT_ID / GMAIL_CLIENT_SECRET trong môi trường, nếu không có thì lấy GOOGLE_CLIENT_ID /
//   GOOGLE_CLIENT_SECRET trong reqsentinel/.env (client "ReqSentinel Web"). Client phải có Authorized redirect URI
//   http://127.0.0.1:8765/gmail-callback
// - Mở link in ra, đăng nhập đúng tài khoản gửi (MAIL_FROM), bấm cho phép.
// - Ghi GMAIL_CLIENT_ID / GMAIL_CLIENT_SECRET / GMAIL_REFRESH_TOKEN vào file env đích
//   (mặc định deploy/secrets/render-notification.env), quyền 600.
import { randomBytes, createHash } from "node:crypto";
import { readFileSync, writeFileSync, existsSync, chmodSync } from "node:fs";
import { createServer } from "node:http";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const PORT = 8765;
const REDIRECT = `http://127.0.0.1:${PORT}/gmail-callback`;
const SCOPE = "https://www.googleapis.com/auth/gmail.send";
const target = process.argv[2] ?? join(ROOT, "deploy", "secrets", "render-notification.env");

function readEnv(file) {
  if (!existsSync(file)) return {};
  const out = {};
  for (const line of readFileSync(file, "utf8").split("\n")) {
    const m = /^([A-Z0-9_]+)=(.*)$/.exec(line.trim());
    if (m) out[m[1]] = m[2].replace(/^["']|["']$/g, "");
  }
  return out;
}

const local = readEnv(join(ROOT, "reqsentinel", ".env"));
const clientId = process.env.GMAIL_CLIENT_ID || local.GOOGLE_CLIENT_ID;
const clientSecret = process.env.GMAIL_CLIENT_SECRET || local.GOOGLE_CLIENT_SECRET;
if (!clientId || !clientSecret) {
  console.error("Thiếu client OAuth: đặt GMAIL_CLIENT_ID / GMAIL_CLIENT_SECRET hoặc GOOGLE_* trong reqsentinel/.env");
  process.exit(1);
}

/** Đặt (hoặc thêm) KEY=value trong file env, giữ nguyên các dòng khác. */
function upsert(file, values) {
  const lines = existsSync(file) ? readFileSync(file, "utf8").split("\n") : [];
  for (const [k, v] of Object.entries(values)) {
    const i = lines.findIndex((l) => l.startsWith(`${k}=`));
    if (i >= 0) lines[i] = `${k}=${v}`;
    else lines.splice(lines.at(-1) === "" ? lines.length - 1 : lines.length, 0, `${k}=${v}`);
  }
  writeFileSync(file, lines.join("\n").replace(/\n?$/, "\n"), { mode: 0o600 });
  chmodSync(file, 0o600);
}

const state = randomBytes(16).toString("hex");
const verifier = randomBytes(32).toString("base64url");
const challenge = createHash("sha256").update(verifier).digest("base64url");
const authUrl =
  "https://accounts.google.com/o/oauth2/v2/auth?" +
  new URLSearchParams({
    client_id: clientId,
    redirect_uri: REDIRECT,
    response_type: "code",
    scope: SCOPE,
    access_type: "offline",
    prompt: "consent select_account",
    state,
    code_challenge: challenge,
    code_challenge_method: "S256",
  });

const server = createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", REDIRECT);
  if (url.pathname !== "/gmail-callback") return res.writeHead(404).end();
  const done = (code, text) => {
    res.writeHead(code, { "content-type": "text/plain; charset=utf-8" }).end(text);
    server.close();
  };
  if (url.searchParams.get("state") !== state) return done(400, "Sai state, chạy lại script.");
  const err = url.searchParams.get("error");
  if (err) {
    console.error(`Google trả lỗi: ${err}`);
    process.exitCode = 1;
    return done(400, `Lỗi: ${err}`);
  }
  try {
    const r = await fetch("https://oauth2.googleapis.com/token", {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({
        code: url.searchParams.get("code") ?? "",
        client_id: clientId,
        client_secret: clientSecret,
        redirect_uri: REDIRECT,
        grant_type: "authorization_code",
        code_verifier: verifier,
      }),
    });
    const data = await r.json();
    if (!r.ok || !data.refresh_token) throw new Error(`${r.status} ${data.error ?? ""} ${data.error_description ?? "không có refresh_token"}`);
    if (!String(data.scope ?? "").includes("gmail.send")) throw new Error("token không có quyền gmail.send (bỏ tick khi cho phép?)");
    upsert(target, { GMAIL_CLIENT_ID: clientId, GMAIL_CLIENT_SECRET: clientSecret, GMAIL_REFRESH_TOKEN: data.refresh_token });
    console.log(`Đã ghi GMAIL_CLIENT_ID / GMAIL_CLIENT_SECRET / GMAIL_REFRESH_TOKEN vào ${target}`);
    done(200, "Xong. Đóng tab này và quay lại terminal.");
  } catch (e) {
    console.error(`Đổi code lấy token thất bại: ${e.message}`);
    process.exitCode = 1;
    done(500, "Thất bại, xem terminal.");
  }
});

server.listen(PORT, "127.0.0.1", () => {
  console.log("Mở link sau, đăng nhập đúng tài khoản gửi mail rồi bấm cho phép:\n");
  console.log(authUrl + "\n");
});
