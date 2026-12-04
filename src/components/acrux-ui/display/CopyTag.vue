<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { Badge, type BadgeVariants } from "../../ui/badge";
import { CopyBtn, EmptyValue, Text, VSeparator } from "../base";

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

const text = computed(() => props.label ?? props.value ?? "");
const isRaw = computed(() => props.variant === "raw");
const badgeVariant = computed(() => (props.variant === "raw" ? undefined : props.variant));
</script>

<template>
  <span v-bind="$attrs" data-slot="copy-tag" :class="cn('inline-flex min-w-0 items-center gap-1', props.class)">
    <Badge v-if="!isRaw" as="span" :variant="badgeVariant" class="min-w-0">
      <Text v-if="text" variant="inlineCode" class="truncate">{{ text }}</Text>
      <EmptyValue v-else />
    </Badge>
    <template v-else>
      <Text v-if="text" variant="inlineCode" class="truncate">{{ text }}</Text>
      <EmptyValue v-else />
    </template>
    <template v-if="value">
      <VSeparator />
      <CopyBtn :value="value" :label="copyLabel" :copied-text="copiedText" :failed-text="copyFailedText" />
    </template>
  </span>
</template>
