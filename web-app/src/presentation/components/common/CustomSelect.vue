<script setup>
// Dropdown theo CSS gốc (.custom-select). Menu được teleport ra <body> với vị trí cố định
// nên không bị cắt khi nằm trong bảng cuộn ngang hay modal. Hỗ trợ bàn phím ↑ ↓ Enter Esc.
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import IssueTypeIcon from "../jira/IssueTypeIcon.vue";
import FlagIcon from "./FlagIcon.vue";
import UserAvatar from "./UserAvatar.vue";

const props = defineProps({
  modelValue: { type: [String, null], default: "" },
  // [{ value, label, badge?, avatar?, issueType? }] — badge: class huy hiệu, vẽ nhãn dạng badge; avatar: người dùng,
  // vẽ ảnh trước nhãn; issueType: { name, subtask } loại issue Jira, vẽ icon trước nhãn; flag: mã ngôn ngữ, vẽ quốc kỳ
  options: { type: Array, required: true },
  placeholder: { type: String, default: "" },
  disabled: { type: Boolean, default: false },
  ariaLabel: { type: String, default: undefined },
});
const emit = defineEmits(["update:modelValue", "open"]); // open: menu vừa mở (để tải danh sách lựa chọn lúc cần)

const open = ref(false);
const highlighted = ref(-1);
const root = ref(null);
const menu = ref(null);
const position = ref({ top: 0, left: 0, width: 0, up: false, maxHeight: 260 });

const selectedIndex = computed(() => props.options.findIndex((o) => o.value === (props.modelValue ?? "")));
const label = computed(() => props.options[selectedIndex.value]?.label ?? props.placeholder);
const badge = computed(() => props.options[selectedIndex.value]?.badge);
const avatar = computed(() => props.options[selectedIndex.value]?.avatar);
const issueType = computed(() => props.options[selectedIndex.value]?.issueType);
const flag = computed(() => props.options[selectedIndex.value]?.flag);

function place() {
  const r = root.value?.getBoundingClientRect();
  if (!r) return;
  // Ô hẹp (vd ô sửa nhanh trong bảng): menu vẫn rộng tối thiểu 220px để đọc đủ tên, và không tràn mép phải màn hình
  const width = Math.max(r.width, 220);
  // Ô sát mép dưới màn hình: menu (cố định, cuộn trang không theo) lật lên trên nếu phía trên rộng hơn;
  // chiều cao menu không vượt chỗ trống để luôn xem được hết (phần thừa cuộn trong menu).
  const below = window.innerHeight - r.bottom - 12;
  const above = r.top - 12;
  const want = Math.min(260, props.options.length * 40 + 10);
  const up = below < want && above > below;
  position.value = {
    top: up ? r.top : r.bottom,
    left: Math.max(8, Math.min(r.left, window.innerWidth - width - 8)),
    width,
    up,
    maxHeight: Math.max(120, Math.min(260, up ? above : below)),
  };
}

function show() {
  if (props.disabled) return;
  document.dispatchEvent(new CustomEvent("custom-select:close-all"));
  place();
  highlighted.value = Math.max(selectedIndex.value, 0);
  open.value = true;
  emit("open");
  nextTick(scrollToHighlighted);
}
function hide() {
  open.value = false;
}
const toggle = () => (open.value ? hide() : show());

function choose(value) {
  if (value !== props.modelValue) emit("update:modelValue", value);
  hide();
}

function scrollToHighlighted() {
  menu.value?.children[highlighted.value]?.scrollIntoView({ block: "nearest" });
}

function onKeydown(e) {
  if (props.disabled) return;
  if (!open.value && ["ArrowDown", "ArrowUp", "Enter", " "].includes(e.key)) {
    e.preventDefault();
    show();
    return;
  }
  if (!open.value) return;
  const n = props.options.length;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    highlighted.value = (highlighted.value + (e.key === "ArrowDown" ? 1 : -1) + n) % n;
    scrollToHighlighted();
  } else if (e.key === "Enter") {
    e.preventDefault();
    const option = props.options[highlighted.value];
    if (option) choose(option.value);
  } else if (e.key === "Escape" || e.key === "Tab") {
    e.stopPropagation();
    hide();
  }
}

function onDocumentClick(e) {
  if (!root.value?.contains(e.target) && !menu.value?.contains(e.target)) hide();
}

// Chỉ gắn listener khi menu đang mở
watch(open, (isOpen) => {
  const method = isOpen ? "addEventListener" : "removeEventListener";
  document[method]("click", onDocumentClick, true);
  document[method]("custom-select:close-all", hide);
  window[method]("resize", hide);
  window[method]("scroll", place, true);
});
onBeforeUnmount(() => hide());
</script>

<template>
  <div ref="root" class="custom-select" :class="{ open, 'is-disabled': disabled }" :data-value="modelValue">
    <button
      type="button"
      class="custom-select-trigger"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-label="ariaLabel"
      :disabled="disabled"
      @click="toggle"
      @keydown="onKeydown"
    >
      <span v-if="badge" class="badge" :class="badge">{{ label }}</span>
      <span v-else-if="avatar" class="cs-person"><UserAvatar :user="avatar" :size="22" round /><span>{{ label }}</span></span>
      <span v-else-if="issueType" class="cs-person"><IssueTypeIcon :type="issueType.name" :subtask="issueType.subtask" /><span>{{ label }}</span></span>
      <span v-else-if="flag" class="cs-person"><FlagIcon :locale="flag" /><span>{{ label }}</span></span>
      <template v-else>{{ label }}</template>
    </button>
    <Teleport to="body">
      <div
        v-if="open"
        class="custom-select open custom-select-floating"
        :style="{ top: `${position.top}px`, left: `${position.left}px`, width: `${position.width}px` }"
      >
        <div
          ref="menu"
          class="custom-select-menu"
          role="listbox"
          :style="position.up ? { top: 'auto', bottom: '4px', maxHeight: `${position.maxHeight}px` } : { maxHeight: `${position.maxHeight}px` }"
        >
          <div v-if="!options.length" class="custom-select-option placeholder">{{ placeholder }}</div>
          <div
            v-for="(o, i) in options"
            :key="o.value"
            class="custom-select-option"
            :class="{ selected: o.value === (modelValue ?? ''), highlighted: i === highlighted }"
            role="option"
            :aria-selected="o.value === (modelValue ?? '')"
            @mouseenter="highlighted = i"
            @click="choose(o.value)"
          >
            <span v-if="o.badge" class="badge" :class="o.badge">{{ o.label }}</span>
            <span v-else-if="o.avatar" class="cs-person"><UserAvatar :user="o.avatar" :size="22" round /><span>{{ o.label }}</span></span>
            <span v-else-if="o.issueType" class="cs-person"><IssueTypeIcon :type="o.issueType.name" :subtask="o.issueType.subtask" /><span>{{ o.label }}</span></span>
            <span v-else-if="o.flag" class="cs-person"><FlagIcon :locale="o.flag" /><span>{{ o.label }}</span></span>
            <template v-else>{{ o.label }}</template>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>
