// ADF (Atlassian Document Format — mô tả, bình luận của Jira) ↔ tài liệu của trình soạn TipTap (ProseMirror JSON).
// Hai bên cùng dạng cây { type, attrs, content, text, marks }, khác tên một số nút / dấu. Nút, dấu trình soạn chưa sửa
// được (bảng, ảnh, panel, màu chữ…) không bị bỏ: giữ nguyên JSON gốc trong nút / dấu "adf*" để lưu lại y như cũ.

export const RAW_BLOCK = "adfBlock";
export const RAW_INLINE = "adfInline";
export const RAW_MARK = "adfMark";

const nodeToPm = { rule: "horizontalRule" };
const markToPm = { strong: "bold", em: "italic" };
const nodeToAdf = { horizontalRule: "rule" };
const markToAdf = { bold: "strong", italic: "em" };

const blockNodes = new Set(["paragraph", "heading", "bulletList", "orderedList", "listItem", "codeBlock", "blockquote", "rule"]);
const inlineNodes = new Set(["text", "hardBreak", "mention"]);
const inlineParents = new Set(["paragraph", "heading", "codeBlock"]);
const simpleMarks = new Set(["strong", "em", "underline", "strike", "code"]);

/** Link mở được: http, https, mailto. Còn lại (javascript:…) giữ dạng dấu lạ, không thành thẻ <a>. */
export function safeHref(href) {
  if (typeof href !== "string") return false;
  try {
    return ["http:", "https:", "mailto:"].includes(new URL(href).protocol);
  } catch {
    return false;
  }
}

const raw = (v) => JSON.stringify(v);

function markToEditor(m) {
  if (simpleMarks.has(m.type)) return { type: markToPm[m.type] ?? m.type };
  if (m.type === "link" && safeHref(m.attrs?.href)) return { type: "link", attrs: { href: m.attrs.href } };
  return { type: RAW_MARK, attrs: { raw: raw(m) } };
}

function toEditor(n, inline) {
  const known = inline ? inlineNodes.has(n.type) : blockNodes.has(n.type);
  if (!known) return { type: inline ? RAW_INLINE : RAW_BLOCK, attrs: { raw: raw(n) } };
  if (n.type === "text") {
    const out = { type: "text", text: n.text ?? "" };
    if (n.marks?.length) out.marks = n.marks.map(markToEditor);
    return out;
  }
  if (n.type === "mention") {
    const text = typeof n.attrs?.text === "string" ? n.attrs.text : "";
    return { type: "mention", attrs: { id: String(n.attrs?.id ?? ""), label: text.replace(/^@/, "") } };
  }
  const out = { type: nodeToPm[n.type] ?? n.type };
  if (n.type === "heading") out.attrs = { level: Math.min(6, Math.max(1, Number(n.attrs?.level) || 1)) };
  if (n.type === "orderedList") out.attrs = { start: Number(n.attrs?.order) || 1 };
  if (n.type === "codeBlock") out.attrs = { language: typeof n.attrs?.language === "string" ? n.attrs.language : null };
  if (n.content?.length) {
    const childInline = inlineParents.has(n.type);
    out.content = n.content.filter((c) => c.type !== "text" || c.text).map((c) => toEditor(c, childInline));
  }
  return out;
}

/** ADF (null: trống) → tài liệu trình soạn; luôn có ít nhất một đoạn để đặt con trỏ. */
export function adfToEditor(doc) {
  const content = (doc?.content ?? []).map((n) => toEditor(n, false));
  return { type: "doc", content: content.length ? content : [{ type: "paragraph" }] };
}

const parseRaw = (attrs) => JSON.parse(String(attrs?.raw));

function markToJira(m) {
  if (m.type === RAW_MARK) return parseRaw(m.attrs);
  if (m.type === "link") return { type: "link", attrs: { href: m.attrs?.href } };
  return { type: markToAdf[m.type] ?? m.type };
}

function toJira(n) {
  if (n.type === RAW_BLOCK || n.type === RAW_INLINE) return parseRaw(n.attrs);
  if (n.type === "text") {
    const out = { type: "text", text: n.text ?? "" };
    if (n.marks?.length) out.marks = n.marks.map(markToJira);
    return out;
  }
  if (n.type === "mention") return { type: "mention", attrs: { id: n.attrs?.id ?? "", text: `@${n.attrs?.label ?? ""}`, accessLevel: "" } };
  const out = { type: nodeToAdf[n.type] ?? n.type };
  if (n.type === "heading") out.attrs = { level: n.attrs?.level };
  if (n.type === "orderedList") out.attrs = { order: n.attrs?.start ?? 1 };
  if (n.type === "codeBlock" && typeof n.attrs?.language === "string" && n.attrs.language) out.attrs = { language: n.attrs.language };
  if (n.content?.length) out.content = n.content.map(toJira);
  else if (n.type === "paragraph" || n.type === "heading") out.content = [];
  return out;
}

const isBlank = (content) => content.every((n) => n.type === "paragraph" && (n.content ?? []).length === 0);

/** Tài liệu trình soạn → ADF gửi Jira. Chỉ toàn đoạn trống: tài liệu rỗng. */
export function editorToAdf(doc) {
  const content = (doc.content ?? []).map(toJira);
  return { type: "doc", version: 1, content: isBlank(content) ? [] : content };
}

/** Tài liệu rỗng (không mô tả, bình luận trống). */
export const adfEmpty = (doc) => !doc || isBlank(doc.content ?? []);

/** Văn bản thường → ADF: mỗi dòng một đoạn (để điền sẵn mô tả gợi ý). */
export function textToAdf(text) {
  const lines = String(text ?? "").split("\n");
  return {
    type: "doc",
    version: 1,
    content: lines.map((l) => (l ? { type: "paragraph", content: [{ type: "text", text: l }] } : { type: "paragraph", content: [] })),
  };
}

/** Chữ thay cho nút trong dòng lạ: mention, emoji, link thẻ, ngày, trạng thái. */
export function inlineLabel(n) {
  const a = n.attrs ?? {};
  const s = (v) => (typeof v === "string" ? v : "");
  switch (n.type) {
    case "mention":
      return s(a.text) || "@";
    case "emoji":
      return s(a.text) || s(a.shortName);
    case "inlineCard":
      return s(a.url);
    case "status":
      return s(a.text);
    case "date": {
      const ms = Number(a.timestamp);
      return Number.isFinite(ms) && ms > 0 ? new Date(ms).toISOString().slice(0, 10) : "";
    }
    default:
      return "";
  }
}

/** Chữ thuần của ADF (dự phòng khi trình soạn không dựng được tài liệu): mỗi khối một dòng. */
export function adfText(doc) {
  const walk = (n) => {
    if (n.type === "text") return n.text ?? "";
    if (n.type === "hardBreak") return "\n";
    return n.content ? n.content.map(walk).join("") : inlineLabel(n);
  };
  return (doc?.content ?? []).map(walk).join("\n").trim();
}
