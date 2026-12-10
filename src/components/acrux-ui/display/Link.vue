<!-- eslint-disable vue/multi-word-component-names, vue/no-reserved-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { Badge, type BadgeVariants } from "../../ui/badge";
import { CopyBtn, EmptyValue, Icon, Text } from "../base";
import { Separator } from "../../ui/separator";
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
const safeHref = computed(() => {
  if (!props.href) return undefined;
  try {
    const url = new URL(props.href, "https://acrux.invalid");
    return url.protocol === "http:" || url.protocol === "https:" ? props.href : undefined;
  } catch {
    return undefined;
  }
});
</script>

<template>
  <span v-bind="$attrs" data-slot="link" :class="cn('inline-flex min-w-0 max-w-full items-center gap-1', props.class)">
    <template v-if="href">
      <Badge v-if="!isRaw" as="span" :variant="badgeVariant" class="min-w-0 w-auto shrink">
        <component
          :is="safeHref ? 'a' : 'span'"
          :href="safeHref"
          :target="safeHref ? '_blank' : undefined"
          :rel="safeHref ? 'noopener noreferrer' : undefined"
          class="inline-flex min-w-0 items-center gap-1"
        >
          <Icon v-if="safeHref" :icon="ExternalLink" />
          <Text variant="inlineCode" class="min-w-0 truncate bg-transparent">{{ label ?? href }}</Text>
          <span v-if="safeHref" class="sr-only">{{ newWindowHint }}</span>
        </component>
      </Badge>
      <component
        :is="safeHref ? 'a' : 'span'"
        v-else
        :href="safeHref"
        :target="safeHref ? '_blank' : undefined"
        :rel="safeHref ? 'noopener noreferrer' : undefined"
        class="inline-flex min-w-0 items-center gap-1 underline underline-offset-2"
      >
        <Icon v-if="safeHref" :icon="ExternalLink" />
        <Text variant="inlineCode" class="min-w-0 truncate">{{ label ?? href }}</Text>
        <span v-if="safeHref" class="sr-only">{{ newWindowHint }}</span>
      </component>
      <Separator as="span" orientation="vertical" data-slot="v-separator" class="mx-1" />
      <CopyBtn :value="href" :label="copyLabel" :copied-text="copiedText" :failed-text="copyFailedText" />
    </template>
    <EmptyValue v-else />
  </span>
</template>
