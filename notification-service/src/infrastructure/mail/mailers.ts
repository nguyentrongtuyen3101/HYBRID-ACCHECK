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

export interface GmailConfig {
  clientId: string;
  clientSecret: string;
  refreshToken: string;
  /** Phải là chính tài khoản Gmail đã cấp quyền (hoặc alias của nó), nếu không Gmail tự thay địa chỉ gửi. */
  from: string;
}

export interface GmailEndpoints {
  token: string;
  send: string;
}

const GOOGLE_ENDPOINTS: GmailEndpoints = {
  token: "https://oauth2.googleapis.com/token",
  send: "https://gmail.googleapis.com/gmail/v1/users/me/messages/send",
};

/**
 * Gửi qua Gmail API (HTTPS, cổng 443) bằng refresh token OAuth của tài khoản gửi, quyền gmail.send.
 * Dùng khi nơi chạy chặn cổng SMTP (gói free của Render) mà không có dịch vụ mail giao dịch.
 */
export class GmailMailer implements Mailer {
  private accessToken = "";
  private expiresAt = 0;
  // Chỉ dựng nội dung MIME (không gửi): Gmail API nhận thư dạng RFC 822 mã base64url
  private readonly composer = nodemailer.createTransport({ streamTransport: true, buffer: true, newline: "windows" });

  constructor(
    private readonly cfg: GmailConfig,
    private readonly log: Logger,
    private readonly endpoints: GmailEndpoints = GOOGLE_ENDPOINTS,
  ) {}

  async send(message: EmailMessage, eventId: string): Promise<void> {
    const email = renderEmail(message.template, message.data, message.locale);
    const built = await this.composer.sendMail({
      from: this.cfg.from,
      to: message.to,
      subject: email.subject,
      html: email.html,
      text: email.text,
      headers: { "X-ReqSentinel-Event": eventId },
    });
    const raw = Buffer.from(built.message as Buffer).toString("base64url");

    let res = await this.post(raw, await this.token());
    if (res.status === 401) res = await this.post(raw, await this.token(true)); // token bị thu hồi / hết hạn sớm
    const body = await res.text();
    if (!res.ok) throw new Error(`Gmail API ${res.status}: ${body.slice(0, 300)}`);
    let messageId: string | undefined;
    try {
      messageId = (JSON.parse(body) as { id?: string }).id;
    } catch {
      /* phản hồi không phải JSON */
    }
    this.log.info("email sent", { eventId, template: message.template, to: message.to, messageId, via: "gmail" });
  }

  private post(raw: string, token: string) {
    return fetch(this.endpoints.send, {
      method: "POST",
      headers: { authorization: `Bearer ${token}`, "content-type": "application/json" },
      body: JSON.stringify({ raw }),
      signal: AbortSignal.timeout(15_000),
    });
  }

  /** Access token còn hạn thì dùng lại; sắp hết (dưới 60 giây) hoặc force thì đổi refresh token lấy cái mới. */
  private async token(force = false): Promise<string> {
    if (!force && this.accessToken && Date.now() < this.expiresAt - 60_000) return this.accessToken;
    const res = await fetch(this.endpoints.token, {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({
        client_id: this.cfg.clientId,
        client_secret: this.cfg.clientSecret,
        refresh_token: this.cfg.refreshToken,
        grant_type: "refresh_token",
      }),
      signal: AbortSignal.timeout(15_000),
    });
    const body = await res.text();
    if (!res.ok) throw new Error(`Google token ${res.status}: ${body.slice(0, 300)}`);
    const data = JSON.parse(body) as { access_token?: string; expires_in?: number };
    if (!data.access_token) throw new Error("Google token: no access_token in response");
    this.accessToken = data.access_token;
    this.expiresAt = Date.now() + (data.expires_in ?? 3600) * 1000;
    return this.accessToken;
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
