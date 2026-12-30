<script setup>
// Soạn ADF như Jira: đậm, nghiêng, gạch dưới, gạch ngang, code, tiêu đề, danh sách, trích dẫn, khối code, link
// (http, https, mailto), hoàn tác, gõ "@" để nhắc người (khi có `mentions`). Nội dung chưa sửa được (bảng, ảnh…)
// giữ nguyên khi lưu. Đổi `key` để làm mới.
import { computed, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { EditorContent, useEditor } from "@tiptap/vue-3";
import { editorToAdf, safeHref } from "../../../domain/adf.js";
import { adfExtensions, editorContent } from "./adfExtensions.js";
import UserAvatar from "../common/UserAvatar.vue";

const props = defineProps({
  initial: { type: Object, default: null },
  label: { type: String, required: true },
  disabled: { type: Boolean, default: false },
  minHeight: { type: String, default: "120px" },
  // người nhắc được bằng "@": [{ account_id, name, avatar_url }]; null = tắt
  mentions: { type: Array, default: null },
});
const emit = defineEmits(["update"]);
const { t } = useI18n();

// ---------- @nhắc người ----------
const fold = (v) => String(v || "").normalize("NFD").replace(/\p{Diacritic}/gu, "").replace(/đ/g, "d").replace(/Đ/g, "D").toLowerCase();
const menu = reactive({ open: false, items: [], index: 0, top: 0, left: 0, up: false, command: null });
function place(p) {
  const r = p.clientRect?.();
  if (!r) return;
  const h = 260;
  menu.up = r.bottom + h > window.innerHeight && r.top > h;
  menu.left = Math.max(8, Math.min(r.left, window.innerWidth - 268));
  menu.top = menu.up ? r.top - 6 : r.bottom + 6;
}
function showMenu(p) {
  Object.assign(menu, { open: true, items: p.items, command: p.command });
  if (menu.index >= p.items.length) menu.index = 0;
  place(p);
}
function pick(person) {
  if (!person || !menu.command) return;
  menu.command({ id: person.account_id, label: person.name });
  menu.open = false;
}
const suggestion = props.mentions
  ? {
      char: "@",
      items: ({ query }) => {
        const q = fold(query);
        return (props.mentions || []).filter((m) => !q || fold(m.name).split(/\s+/).some((w) => w.startsWith(q)) || fold(m.name).startsWith(q)).slice(0, 8);
      },
      render: () => ({
        onStart: (p) => {
          menu.index = 0;
          showMenu(p);
        },
        onUpdate: showMenu,
        onKeyDown: ({ event }) => {
          if (!menu.open) return false;
          const n = menu.items.length;
          if (event.key === "ArrowDown" && n) menu.index = (menu.index + 1) % n;
          else if (event.key === "ArrowUp" && n) menu.index = (menu.index + n - 1) % n;
          else if ((event.key === "Enter" || event.key === "Tab") && n) pick(menu.items[menu.index]);
          else if (event.key === "Escape") menu.open = false;
          else return false;
          return true;
        },
        onExit: () => {
          menu.open = false;
        },
      }),
    }
  : null;

const extensions = adfExtensions((type) => t("adf.unsupported", { type }), suggestion);
const state = editorContent(props.initial, extensions);
const editor = useEditor({
  extensions,
  content: state.content,
  editable: !props.disabled,
  injectCSS: false,
  editorProps: {
    attributes: {
      class: "adf-content adf-editable",
      style: `min-height:${props.minHeight}`,
      "aria-label": props.label,
      "aria-multiline": "true",
      role: "textbox",
    },
  },
  onUpdate: ({ editor: e }) => emit("update", editorToAdf(e.getJSON())),
});

const c = () => editor.value.chain().focus();
const on = (name, attrs) => !!editor.value?.isActive(name, attrs);
const tools = computed(() => [
  { key: "bold", label: "B", style: "font-weight:700", on: on("bold"), run: () => c().toggleBold().run() },
  { key: "italic", label: "I", style: "font-style:italic", on: on("italic"), run: () => c().toggleItalic().run() },
  { key: "underline", label: "U", style: "text-decoration:underline", on: on("underline"), run: () => c().toggleUnderline().run() },
  { key: "strike", label: "S", style: "text-decoration:line-through", on: on("strike"), run: () => c().toggleStrike().run() },
  { key: "code", label: "</>", on: on("code"), run: () => c().toggleCode().run() },
  { key: "heading", label: "H", on: on("heading", { level: 3 }), run: () => c().toggleHeading({ level: 3 }).run() },
  { key: "bullet", label: "•", on: on("bulletList"), run: () => c().toggleBulletList().run() },
  { key: "ordered", label: "1.", on: on("orderedList"), run: () => c().toggleOrderedList().run() },
  { key: "quote", label: "❝", on: on("blockquote"), run: () => c().toggleBlockquote().run() },
  { key: "codeBlock", label: "{ }", on: on("codeBlock"), run: () => c().toggleCodeBlock().run() },
  { key: "link", label: "🔗", on: on("link") || linking.value, run: toggleLink },
  { key: "undo", label: "↶", run: () => c().undo().run(), disabled: !editor.value?.can().undo() },
  { key: "redo", label: "↷", run: () => c().redo().run(), disabled: !editor.value?.can().redo() },
]);

const linking = ref(false);
const url = ref("");
const badUrl = ref(false);
function toggleLink() {
  linking.value = !linking.value;
  url.value = editor.value?.getAttributes("link").href || "";
  badUrl.value = false;
}
function applyLink() {
  const v = url.value.trim();
  if (!safeHref(v)) {
    badUrl.value = true;
    return;
  }
  const e = editor.value;
  const chain = e.chain().focus().extendMarkRange("link");
  if (e.state.selection.empty && !e.isActive("link")) {
    chain.insertContent({ type: "text", text: v, marks: [{ type: "link", attrs: { href: v } }] }).run();
  } else {
    chain.setLink({ href: v }).run();
  }
  linking.value = false;
}
function removeLink() {
  editor.value.chain().focus().extendMarkRange("link").unsetLink().run();
  linking.value = false;
}

/** Chèn "@Tên " vào cuối (nút Trả lời bình luận, như Jira). */
function insertMention(person) {
  const e = editor.value;
  if (!e || !person?.account_id) return;
  e.chain().focus("end").insertContent([{ type: "mention", attrs: { id: person.account_id, label: person.name } }, { type: "text", text: " " }]).run();
}
defineExpose({ insertMention, focus: () => editor.value?.commands.focus("end") });
</script>

<template>
  <p v-if="!state.ok" class="alert alert-error">{{ t("adf.cannotEdit") }}</p>
  <div v-else class="adf-editor" :class="{ disabled }">
    <div v-if="editor" class="adf-toolbar" role="toolbar" :aria-label="t('adf.toolbar')">
      <button
        v-for="b in tools"
        :key="b.key"
        type="button"
        class="adf-tool"
        :class="{ on: b.on }"
        :style="b.style"
        :title="t(`adf.${b.key}`)"
        :aria-label="t(`adf.${b.key}`)"
        :aria-pressed="b.on === undefined ? undefined : b.on"
        :disabled="disabled || b.disabled"
        @mousedown.prevent
        @click="b.run"
      >
        {{ b.label }}
      </button>
    </div>
    <div v-if="linking" class="adf-linkrow">
      <input
        v-model="url"
        class="field"
        :aria-label="t('adf.linkUrl')"
        placeholder="https://"
        @keydown.enter.prevent="applyLink"
        @keydown.esc="linking = false"
        @input="badUrl = false"
      />
      <button type="button" class="btn btn-secondary btn-sm" @click="applyLink">{{ t("adf.linkApply") }}</button>
      <button v-if="on('link')" type="button" class="btn btn-secondary btn-sm" @click="removeLink">{{ t("adf.linkRemove") }}</button>
      <span v-if="badUrl" class="muted" role="alert">{{ t("adf.linkInvalid") }}</span>
    </div>
    <EditorContent :editor="editor" />
    <Teleport to="body">
      <ul
        v-if="menu.open"
        class="adf-mention-menu"
        :class="{ up: menu.up }"
        :style="{ top: `${menu.top}px`, left: `${menu.left}px` }"
        role="listbox"
        :aria-label="t('adf.mentionList')"
      >
        <li v-if="!menu.items.length" class="muted">{{ t("adf.mentionNone") }}</li>
        <li
          v-for="(m, i) in menu.items"
          :key="m.account_id"
          role="option"
          :aria-selected="i === menu.index"
          :class="{ on: i === menu.index }"
          @mousedown.prevent="pick(m)"
          @mouseenter="menu.index = i"
        >
          <UserAvatar :user="{ full_name: m.name, avatar_url: m.avatar_url || '' }" :size="22" round />
          <span>{{ m.name }}</span>
        </li>
      </ul>
    </Teleport>
  </div>
</template>
