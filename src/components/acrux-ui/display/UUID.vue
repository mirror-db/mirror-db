<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { CopyBtn, EmptyValue, Text, VSeparator } from "../base";

defineOptions({ name: "UUID", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    copy?: boolean;
    short?: number;
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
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
  <span v-bind="$attrs" data-slot="uuid" :class="cn('inline-flex min-w-0 items-center gap-1', props.class)">
    <Text v-if="value" variant="inlineCode" class="truncate text-xs" :title="value">{{ shortened }}</Text>
    <EmptyValue v-else />
    <template v-if="value && copy">
      <VSeparator />
      <CopyBtn :value="value" :label="copyLabel" :copied-text="copiedText" :failed-text="copyFailedText" />
    </template>
  </span>
</template>
