<!-- eslint-disable vue/multi-word-component-names, vue/no-reserved-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { Badge, type BadgeVariants } from "../../ui/badge";
import { CopyBtn, EmptyValue, Icon, Text, VSeparator } from "../base";
import { ExternalLink } from "@lucide/vue";

defineOptions({ name: "Link", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    label?: string;
    href?: string | null;
    variant?: BadgeVariants["variant"] | "raw";
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    newWindowHint?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: undefined,
    href: undefined,
    variant: "raw",
    copyLabel: "复制链接",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    newWindowHint: "（在新窗口打开）",
    class: undefined,
  },
);

const isRaw = computed(() => props.variant === "raw");
const badgeVariant = computed(() => (props.variant === "raw" ? undefined : props.variant));
</script>

<template>
  <span v-bind="$attrs" data-slot="link" :class="cn('inline-flex min-w-0 items-center gap-1', props.class)">
    <template v-if="href">
      <Badge v-if="!isRaw" as="span" :variant="badgeVariant" class="min-w-0">
        <a :href="href" target="_blank" rel="noopener noreferrer" class="inline-flex min-w-0 items-center gap-1">
          <Icon :icon="ExternalLink" />
          <Text variant="inlineCode" class="truncate">{{ label ?? href }}</Text>
          <span class="sr-only">{{ newWindowHint }}</span>
        </a>
      </Badge>
      <a
        v-else
        :href="href"
        target="_blank"
        rel="noopener noreferrer"
        class="inline-flex min-w-0 items-center gap-1 underline underline-offset-2"
      >
        <Icon :icon="ExternalLink" />
        <Text variant="inlineCode" class="truncate">{{ label ?? href }}</Text>
        <span class="sr-only">{{ newWindowHint }}</span>
      </a>
      <VSeparator />
      <CopyBtn :value="href" :label="copyLabel" :copied-text="copiedText" :failed-text="copyFailedText" />
    </template>
    <EmptyValue v-else />
  </span>
</template>
