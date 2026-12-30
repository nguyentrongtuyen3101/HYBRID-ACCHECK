<script setup>
// Xem ADF (mô tả, bình luận Jira) đúng định dạng; link mở tab mới.
import { computed, watch } from "vue";
import { useI18n } from "vue-i18n";
import { EditorContent, useEditor } from "@tiptap/vue-3";
import { adfText } from "../../../domain/adf.js";
import { adfExtensions, editorContent } from "./adfExtensions.js";

const props = defineProps({
  doc: { type: Object, default: null },
  empty: { type: String, default: "" },
});
const { t } = useI18n();
const extensions = adfExtensions((type) => t("adf.unsupported", { type }));
const state = computed(() => editorContent(props.doc, extensions));
const blank = computed(() => !props.doc || !(props.doc.content || []).length);
const editor = useEditor({
  extensions,
  content: state.value.ok ? state.value.content : undefined,
  editable: false,
  injectCSS: false,
  editorProps: { attributes: { class: "adf-content" } },
});
watch(state, (s) => s.ok && editor.value?.commands.setContent(s.content, { emitUpdate: false }));
</script>

<template>
  <p v-if="blank" class="muted">{{ empty }}</p>
  <p v-else-if="!state.ok" class="adf-content" style="white-space: pre-wrap">{{ adfText(doc) }}</p>
  <EditorContent v-else :editor="editor" />
</template>
