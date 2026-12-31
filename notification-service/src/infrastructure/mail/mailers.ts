import nodemailer, { type Transporter } from "nodemailer";
import type { Logger, Mailer } from "../../application/ports.js";
import type { EmailMessage } from "../../domain/notification.js";
import { renderEmail } from "./templates.js";

export interface SmtpConfig {
  host: string;
  port: number;
  secure: boolean;
  user: string;
  pass: string;
  from: string;
}

export class SmtpMailer implements Mailer {
  private readonly transport: Transporter;

  constructor(
    private readonly cfg: SmtpConfig,
    private readonly log: Logger,
  ) {
    this.transport = nodemailer.createTransport({
      host: cfg.host,
      port: cfg.port,
      secure: cfg.secure,
      auth: cfg.user ? { user: cfg.user, pass: cfg.pass } : undefined,
    });
  }

  async send(message: EmailMessage, eventId: string): Promise<void> {
    const email = renderEmail(message.template, message.data, message.locale);
    const info = await this.transport.sendMail({
      from: this.cfg.from,
      to: message.to,
      subject: email.subject,
      html: email.html,
      text: email.text,
      headers: { "X-ReqSentinel-Event": eventId },
    });
    this.log.info("email sent", { eventId, template: message.template, to: message.to, messageId: info.messageId });
  }
}

/** Tách "Tên <email@x>" thành tên và địa chỉ. */
export function parseAddress(from: string): { name?: string; email: string } {
  const m = /^\s*(.*?)\s*<([^>]+)>\s*$/.exec(from);
  const name = m?.[1]?.replace(/^"|"$/g, "");
  const email = (m?.[2] ?? from).trim();
  return name ? { name, email } : { email };
}

/**
 * Gửi qua HTTP API của Brevo (cổng 443). Dùng khi nơi chạy chặn cổng SMTP 465/587,
 * vd gói free của Render. Địa chỉ gửi (MAIL_FROM) phải là sender đã xác minh trong Brevo.
 */
export class BrevoMailer implements Mailer {
  constructor(
    private readonly apiKey: string,
    private readonly from: string,
    private readonly log: Logger,
    private readonly endpoint = "https://api.brevo.com/v3/smtp/email",
  ) {}

  async send(message: EmailMessage, eventId: string): Promise<void> {
    const email = renderEmail(message.template, message.data, message.locale);
    const res = await fetch(this.endpoint, {
      method: "POST",
      headers: { "api-key": this.apiKey, "content-type": "application/json", accept: "application/json" },
      body: JSON.stringify({
        sender: parseAddress(this.from),
        to: [{ email: message.to }],
        subject: email.subject,
        htmlContent: email.html,
        textContent: email.text,
        headers: { "X-ReqSentinel-Event": eventId },
      }),
      signal: AbortSignal.timeout(15_000),
    });
    const raw = await res.text();
    if (!res.ok) throw new Error(`Brevo API ${res.status}: ${raw.slice(0, 300)}`);
    let messageId: string | undefined;
    try {
      messageId = (JSON.parse(raw) as { messageId?: string }).messageId;
    } catch {
      /* phản hồi không phải JSON */
    }
    this.log.info("email sent", { eventId, template: message.template, to: message.to, messageId, via: "brevo" });
  }
}

/** Dùng khi chưa cấu hình SMTP (dev): chỉ ghi log nội dung email. */
export class LogMailer implements Mailer {
  constructor(private readonly log: Logger) {}

  async send(message: EmailMessage, eventId: string): Promise<void> {
    const email = renderEmail(message.template, message.data, message.locale);
    this.log.warn("SMTP not configured, email not sent", {
      eventId,
      to: message.to,
      subject: email.subject,
      text: email.text,
    });
  }
}
