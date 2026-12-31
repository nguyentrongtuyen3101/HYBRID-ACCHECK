import { afterEach, describe, expect, it } from "vitest";
import { formatDate } from "../src/infrastructure/mail/templates.js";

// 14:30 UTC = 21:30 giờ Việt Nam, cho mọi ngôn ngữ người nhận.
const at = "2026-12-31T14:30:00Z";

describe("formatDate", () => {
  afterEach(() => delete process.env.MAIL_TIME_ZONE);

  it("uses Vietnam time for every locale by default", () => {
    expect(formatDate(at, "vi")).toBe("21:30, 31/12/2026 (GMT+7)");
    expect(formatDate(at, "en")).toMatch(/9:30\s?PM \(GMT\+7\)$/);
    expect(formatDate(at, "ja")).toMatch(/21:30 \(GMT\+7\)$/);
  });

  it("follows MAIL_TIME_ZONE", () => {
    process.env.MAIL_TIME_ZONE = "UTC";
    expect(formatDate(at, "vi")).toBe("14:30, 31/12/2026 (GMT+0)");
  });
});
