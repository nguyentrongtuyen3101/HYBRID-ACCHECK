<script setup>
// Icon loại issue giống Jira: ô vuông màu + ký hiệu trắng (Task ✓ xanh dương, Bug ● đỏ, Story 🔖 xanh lá,
// Epic ⚡ tím, Sub-task ô con xanh nhạt...). Loại lạ dùng ô xám.
import { computed } from "vue";

const props = defineProps({
  type: { type: String, default: "" }, // tên loại issue trên Jira
  subtask: { type: Boolean, default: false },
  size: { type: Number, default: 16 },
});

const kind = computed(() => {
  const n = props.type.trim().toLowerCase();
  if (props.subtask || /sub-?task|subtask|công việc con|サブタスク/.test(n)) return "subtask";
  if (/bug|lỗi|バグ/.test(n)) return "bug";
  if (/story|câu chuyện|ストーリー/.test(n)) return "story";
  if (/epic|エピック/.test(n)) return "epic";
  if (/improvement|feature|cải tiến|tính năng|改善|新機能/.test(n)) return "feature";
  if (/task|nhiệm vụ|công việc|タスク/.test(n)) return "task";
  return "other";
});
</script>

<template>
  <svg class="issue-type" :class="`it-${kind}`" :width="size" :height="size" viewBox="0 0 16 16" role="img" :aria-label="type">
    <title>{{ type }}</title>
    <rect width="16" height="16" rx="3" class="it-bg" />
    <path v-if="kind === 'task'" d="M4.5 8.2 7 10.6l4.6-5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
    <circle v-else-if="kind === 'bug'" cx="8" cy="8" r="3.4" fill="#fff" />
    <path v-else-if="kind === 'story'" d="M5 3.5h6v9L8 10.4 5 12.5z" fill="#fff" />
    <path v-else-if="kind === 'epic'" d="M9 2.8 4.8 9h3l-.8 4.2L11.2 7h-3z" fill="#fff" />
    <g v-else-if="kind === 'subtask'" fill="none" stroke="#fff" stroke-width="1.5">
      <rect x="3.5" y="3.5" width="5" height="5" rx="1" />
      <rect x="7.5" y="7.5" width="5" height="5" rx="1" fill="#fff" />
    </g>
    <path v-else-if="kind === 'feature'" d="M8 4v8M4 8h8" stroke="#fff" stroke-width="2" stroke-linecap="round" />
    <circle v-else cx="8" cy="8" r="2" fill="#fff" />
  </svg>
</template>

<style scoped>
.issue-type { flex: none; display: inline-block; vertical-align: middle; }
.it-task .it-bg { fill: #4bade8; }
.it-bug .it-bg { fill: #e5493a; }
.it-story .it-bg { fill: #63ba3c; }
.it-epic .it-bg { fill: #904ee2; }
.it-subtask .it-bg { fill: #6fc7f0; }
.it-feature .it-bg { fill: #36b37e; }
.it-other .it-bg { fill: #8993a4; }
</style>
