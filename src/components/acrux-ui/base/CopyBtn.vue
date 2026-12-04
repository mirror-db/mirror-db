<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { nextTick, onBeforeUnmount, ref } from "vue";
import { cn } from "cn";
import { Check, Copy } from "@lucide/vue";
import IconBtn from "./IconBtn.vue";

defineOptions({ name: "CopyBtn", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    label?: string;
    copiedText?: string;
    failedText?: string;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: "复制",
    copiedText: "已复制",
    failedText: "复制失败",
    disabled: false,
    class: undefined,
  },
);

type CopyStatus = "idle" | "copied" | "error";

const status = ref<CopyStatus>("idle");
const message = ref("");

let timer: ReturnType<typeof setTimeout> | undefined;

const clearTimer = () => {
  if (timer !== undefined) {
    clearTimeout(timer);
    timer = undefined;
  }
};

const setStatus = (next: Exclude<CopyStatus, "idle">) => {
  clearTimer();
  status.value = next;
  // 先清空再写入，重复点击时 live region 内容仍会变化，辅助技术可以再次播报。
  message.value = "";
  void nextTick(() => {
    message.value = next === "error" ? props.failedText : props.copiedText;
  });
  timer = setTimeout(() => {
    status.value = "idle";
    message.value = "";
    timer = undefined;
  }, 2000);
};

const onCopy = async () => {
  if (props.disabled || !props.value) return;
  try {
    await navigator.clipboard.writeText(props.value);
    setStatus("copied");
  } catch {
    setStatus("error");
  }
};

onBeforeUnmount(clearTimer);
</script>

<template>
  <span data-slot="copy-btn" :class="cn('inline-flex items-center gap-1', props.class)">
    <IconBtn
      v-bind="$attrs"
      :icon="status === 'copied' ? Check : Copy"
      :aria-label="label"
      :disabled="disabled || !value"
      size="icon-xs"
      class="shrink-0"
      @click="onCopy"
    />
    <span v-if="message" role="status" :class="status === 'error' ? 'text-destructive text-xs' : 'sr-only'">
      {{ message }}
    </span>
  </span>
</template>
