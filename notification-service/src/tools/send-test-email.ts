// Kiểm tra cấu hình gửi mail rồi gửi 1 email mẫu (template lời mời thật).
// Có GMAIL_CLIENT_ID / GMAIL_CLIENT_SECRET / GMAIL_REFRESH_TOKEN thì thử Gmail API, không thì thử SMTP.
// Chạy: npm run mail:test -- you@example.com [vi|en|ja]
//   Gmail, lấy biến từ file secret: npx tsx --env-file=../deploy/secrets/render-notification.env src/tools/send-test-email.ts you@x
import nodemailer from "nodemailer";
import { loadConfig } from "../config.js";
import { toLocale } from "../domain/notification.js";
import { consoleLogger as log } from "../infrastructure/logger.js";
import { GmailMailer, SmtpMailer } from "../infrastructure/mail/mailers.js";
import type { EmailMessage } from "../domain/notification.js";

async function main() {
  const to = process.argv[2];
  if (!to?.includes("@")) throw new Error("Usage: npm run mail:test -- you@example.com [vi|en|ja]");
  const sample = (subject: string): EmailMessage => ({
    to,
    template: "project_invitation",
    locale: toLocale(process.argv[3]),
    data: {
      projectName: subject,
      inviterName: "ReqSentinel",
      role: "viewer",
      acceptUrl: "http://localhost:5173/",
      expiresAt: new Date(Date.now() + 7 * 86400_000).toISOString(),
    },
  });

  const { GMAIL_CLIENT_ID: clientId, GMAIL_CLIENT_SECRET: clientSecret, GMAIL_REFRESH_TOKEN: refreshToken } = process.env;
  if (clientId && clientSecret && refreshToken) {
    const from = process.env.MAIL_FROM || "ReqSentinel <me>";
    await new GmailMailer({ clientId, clientSecret, refreshToken, from }, log).send(sample("Gmail API test"), "gmail-test");
    return;
  }

  const { smtp } = loadConfig();
  if (!smtp.host) throw new Error("SMTP_HOST is empty in .env");

  const transport = nodemailer.createTransport({
    host: smtp.host,
    port: smtp.port,
    secure: smtp.secure,
    auth: smtp.user ? { user: smtp.user, pass: smtp.pass } : undefined,
  });
  await transport.verify();
  log.info("SMTP login ok", { host: smtp.host, port: smtp.port, user: smtp.user });

  await new SmtpMailer(smtp, log).send(sample("SMTP test"), "smtp-test");
}

main().catch((err) => {
  log.error("mail test failed", { err: String(err?.message ?? err) });
  process.exit(1);
});
