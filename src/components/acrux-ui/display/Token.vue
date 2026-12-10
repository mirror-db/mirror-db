<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, ref } from "vue";
import { RotateCcw } from "@lucide/vue";
import { Icon, IconBtn } from "../base";
import { Spinner } from "../../ui/spinner";
import ValueDisplay, { type ValueDisplayVariant } from "./ValueDisplay.vue";

defineOptions({ name: "Token", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    variant?: ValueDisplayVariant;
    copy?: boolean;
    suffix?: number;
    prefix?: number;
    onRotate?: () => Promise<unknown>;
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    rotateLabel?: string;
    rotatingLabel?: string;
    retryLabel?: string;
    rotateErrorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    variant: "raw",
    copy: true,
    suffix: 4,
    prefix: 0,
    onRotate: undefined,
    copyLabel: "复制令牌",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    rotateLabel: "轮换令牌",
    rotatingLabel: "正在轮换令牌",
    retryLabel: "重试轮换令牌",
    rotateErrorText: "轮换失败",
    class: undefined,
  },
);

const rotating = ref(false);
const rotateError = ref("");

const masked = computed(() => {
  const value = props.value ?? "";
  if (!value) return "";
  const prefixLength = Math.max(props.prefix, 0);
  const suffixLength = Math.max(props.suffix, 0);
  // 长度不超过前后缀之和时全部遮罩，避免把完整值直接暴露出去。
  if (value.length <= prefixLength + suffixLength) return "•".repeat(value.length);
  const head = value.slice(0, prefixLength);
  const tail = suffixLength > 0 ? value.slice(-suffixLength) : "";
  return `${head}${"•".repeat(value.length - prefixLength - suffixLength)}${tail}`;
});

const rotate = async () => {
  if (!props.onRotate || rotating.value) return;
  rotating.value = true;
  rotateError.value = "";
  try {
    await props.onRotate();
  } catch (error) {
    rotateError.value =
      error instanceof Error && error.message ? `${props.rotateErrorText}：${error.message}` : props.rotateErrorText;
  } finally {
    rotating.value = false;
  }
};

const rotateAriaLabel = computed(() => {
  if (rotateError.value) return props.retryLabel;
  return rotating.value ? props.rotatingLabel : props.rotateLabel;
});
</script>

<template>
  <ValueDisplay
    v-bind="$attrs"
    data-slot="token"
    :value="value"
    :label="masked"
    :variant="variant"
    :copy="copy"
    :copy-label="copyLabel"
    :copied-text="copiedText"
    :copy-failed-text="copyFailedText"
    :class="props.class"
  >
    <template v-if="onRotate" #actions>
      <IconBtn :aria-label="rotateAriaLabel" :disabled="rotating" size="icon-xs" class="shrink-0" @click="rotate">
        <Spinner v-if="rotating" aria-hidden="true" />
        <Icon v-else :icon="RotateCcw" />
      </IconBtn>
    </template>
    <template #status>
      <span v-if="rotateError" role="alert" class="text-destructive min-w-0 text-xs break-all">{{ rotateError }}</span>
    </template>
  </ValueDisplay>
</template>
