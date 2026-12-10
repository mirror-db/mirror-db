<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import type { BadgeVariants } from "../../ui/badge";
import ValueDisplay from "./ValueDisplay.vue";

defineOptions({ name: "CopyTag", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    label?: string;
    value?: string;
    variant?: BadgeVariants["variant"] | "raw";
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: undefined,
    value: undefined,
    variant: "raw",
    copyLabel: "复制标签",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    class: undefined,
  },
);
</script>

<template>
  <ValueDisplay
    v-bind="$attrs"
    data-slot="copy-tag"
    :value="value"
    :label="label"
    :variant="variant"
    :class="props.class"
    copy
    :copy-label="copyLabel"
    :copied-text="copiedText"
    :copy-failed-text="copyFailedText"
  />
</template>
