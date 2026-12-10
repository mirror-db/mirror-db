<script lang="ts">
import type { BadgeVariants } from "../../ui/badge";

export type ValueDisplayVariant = BadgeVariants["variant"] | "raw";
</script>

<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, useSlots } from "vue";
import { cn } from "cn";
import { Badge } from "../../ui/badge";
import { CopyBtn, EmptyValue, Text } from "../base";
import { Separator } from "../../ui/separator";

defineOptions({ name: "ValueDisplay", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value?: string | null;
    label?: string;
    variant?: ValueDisplayVariant;
    copy?: boolean;
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    title?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    value: undefined,
    label: undefined,
    variant: "raw",
    copy: false,
    copyLabel: "复制",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    title: undefined,
    class: undefined,
  },
);

const slots = useSlots();
const text = computed(() => props.label ?? props.value ?? "");
const hasValue = computed(() => Boolean(props.value));
const hasText = computed(() => Boolean(text.value) || (hasValue.value && Boolean(slots.default)));
const isRaw = computed(() => props.variant === "raw");
const badgeVariant = computed(() => (props.variant === "raw" ? undefined : props.variant));
const showCopy = computed(() => props.copy && hasValue.value);
const showActions = computed(() => hasValue.value && (showCopy.value || Boolean(slots.actions)));
</script>

<template>
  <span
    data-slot="value-display"
    v-bind="$attrs"
    :class="cn('inline-flex min-w-0 max-w-full items-center gap-1', props.class)"
  >
    <Badge
      v-if="!isRaw"
      as="span"
      :variant="badgeVariant"
      :class="['min-w-0 max-w-full w-auto shrink', slots.default && 'h-auto whitespace-normal']"
    >
      <Text v-if="hasText" variant="inlineCode" :title="title" class="min-w-0 max-w-full truncate bg-transparent">
        <slot v-if="slots.default" />
        <template v-else>{{ text }}</template>
      </Text>
      <EmptyValue v-else />
    </Badge>
    <template v-else>
      <Text v-if="hasText" variant="inlineCode" :title="title" class="min-w-0 max-w-full truncate">
        <slot v-if="slots.default" />
        <template v-else>{{ text }}</template>
      </Text>
      <EmptyValue v-else />
    </template>

    <template v-if="showActions">
      <Separator as="span" orientation="vertical" data-slot="v-separator" class="mx-1" />
      <CopyBtn
        v-if="showCopy"
        :value="value ?? ''"
        :label="copyLabel"
        :copied-text="copiedText"
        :failed-text="copyFailedText"
      />
      <slot name="actions" />
    </template>
    <slot name="status" />
  </span>
</template>
