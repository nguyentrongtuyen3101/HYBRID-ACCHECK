// Cấu hình TipTap dùng chung cho trình soạn / trình xem ADF.
import { getSchema, Mark, mergeAttributes, Node } from "@tiptap/vue-3";
import StarterKit from "@tiptap/starter-kit";
import Mention from "@tiptap/extension-mention";
import { adfToEditor, inlineLabel, RAW_BLOCK, RAW_INLINE, RAW_MARK, safeHref } from "../../../domain/adf.js";

const rawAttr = {
  raw: {
    default: "{}",
    parseHTML: (el) => el.getAttribute("data-adf-raw") ?? "{}",
    renderHTML: (a) => ({ "data-adf-raw": a.raw }),
  },
};

function parse(raw) {
  try {
    return JSON.parse(String(raw));
  } catch {
    return { type: "unknown" };
  }
}

/** Nút khối chưa sửa được (bảng, ảnh, panel…): một ô ghi chú, giữ nguyên JSON gốc khi lưu. */
const RawBlock = Node.create({
  name: RAW_BLOCK,
  group: "block",
  atom: true,
  selectable: true,
  draggable: false,
  addOptions: () => ({ label: (type) => type }),
  addAttributes: () => rawAttr,
  parseHTML: () => [{ tag: "div[data-adf-raw]" }],
  renderHTML({ node, HTMLAttributes }) {
    return ["div", mergeAttributes(HTMLAttributes, { class: "adf-raw-block" }), this.options.label(parse(node.attrs.raw).type)];
  },
});

/** Nút trong dòng chưa sửa được (mention, emoji, ngày…): hiện chữ tương ứng, giữ nguyên JSON gốc. */
const RawInline = Node.create({
  name: RAW_INLINE,
  group: "inline",
  inline: true,
  atom: true,
  selectable: true,
  addAttributes: () => rawAttr,
  parseHTML: () => [{ tag: "span[data-adf-raw]" }],
  renderHTML({ node, HTMLAttributes }) {
    const n = parse(node.attrs.raw);
    return ["span", mergeAttributes(HTMLAttributes, { class: "adf-raw-inline" }), inlineLabel(n) || `[${n.type}]`];
  },
});

/** Dấu chưa sửa được (màu chữ…): chữ giữ nguyên, dấu giữ nguyên JSON gốc. */
const RawMark = Mark.create({
  name: RAW_MARK,
  excludes: "",
  addAttributes: () => rawAttr,
  parseHTML: () => [{ tag: "span[data-adf-raw]" }],
  renderHTML: ({ HTMLAttributes }) => ["span", HTMLAttributes, 0],
});

/** @nhắc người như Jira: hiện "@Tên"; suggestion (chỉ trình soạn) mở danh sách người khi gõ "@". */
function mentionExtension(suggestion) {
  return Mention.configure({
    HTMLAttributes: { class: "adf-mention" },
    renderText: ({ node }) => `@${node.attrs.label ?? ""}`,
    renderHTML: ({ options, node }) => ["span", options.HTMLAttributes, `@${node.attrs.label ?? ""}`],
    ...(suggestion ? { suggestion } : {}),
  });
}

export function adfExtensions(unsupportedLabel, suggestion = null) {
  return [
    StarterKit.configure({
      trailingNode: false, // không tự thêm đoạn trống cuối: lưu lại phải y như Jira trả
      link: {
        openOnClick: false,
        autolink: true,
        isAllowedUri: (url) => safeHref(url),
        shouldAutoLink: (url) => safeHref(url),
        HTMLAttributes: { rel: "noopener noreferrer nofollow", target: "_blank" },
      },
    }),
    mentionExtension(suggestion),
    RawBlock.configure({ label: unsupportedLabel }),
    RawInline,
    RawMark,
  ];
}

/** Tài liệu ADF dựng được bằng schema của trình soạn không (nút lạ đặt sai chỗ…). */
export function editorContent(doc, extensions) {
  const content = adfToEditor(doc);
  try {
    getSchema(extensions).nodeFromJSON(content).check();
    return { content, ok: true };
  } catch {
    return { content, ok: false };
  }
}
