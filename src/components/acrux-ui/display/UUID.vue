<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import ValueDisplay, { type ValueDisplayVariant } from "./ValueDisplay.vue";

defineOptions({ name: "UUID", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    variant?: ValueDisplayVariant;
    copy?: boolean;
    short?: number;
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    variant: "raw",
    copy: true,
    short: 12,
    copyLabel: "复制 UUID",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    class: undefined,
  },
);

// 主键是 UUIDv7（时间有序），同一批次 ID 的时间前缀几乎相同、尾部熵最高；
// 默认只展示末 12 位以便区分，复制时仍复制完整值。
const shortened = computed(() => {
  const size = Math.max(props.short, 0);
  return size === 0 ? props.value : props.value.slice(-size);
});
</script>

<template>
  <ValueDisplay
    v-bind="$attrs"
    data-slot="uuid"
    :value="value"
    :label="shortened"
    :variant="variant"
    :copy="copy"
    :copy-label="copyLabel"
    :copied-text="copiedText"
    :copy-failed-text="copyFailedText"
    :title="value"
    :class="props.class"
  />
</template>
