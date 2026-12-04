<!-- eslint-disable vue/multi-word-component-names, vue/no-reserved-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { cn } from "cn";

defineOptions({ name: "Text", inheritAttrs: false });

type TextVariant =
  | "h1"
  | "h2"
  | "h3"
  | "h4"
  | "section"
  | "subsection"
  | "body"
  | "lead"
  | "large"
  | "small"
  | "muted"
  | "blockquote"
  | "list"
  | "inlineCode";

// eslint-disable-next-line no-undef -- DOM lib supplies this global type.
type NativeTag = keyof HTMLElementTagNameMap;

const props = withDefaults(
  defineProps<{
    variant?: TextVariant;
    as?: NativeTag;
    class?: HTMLAttributes["class"];
  }>(),
  {
    variant: "body",
    as: undefined,
    class: undefined,
  },
);

const variantTags: Record<TextVariant, NativeTag> = {
  h1: "h1",
  h2: "h2",
  h3: "h3",
  h4: "h4",
  section: "h2",
  subsection: "h3",
  body: "p",
  lead: "p",
  large: "div",
  small: "small",
  muted: "p",
  blockquote: "blockquote",
  list: "ul",
  inlineCode: "code",
};

// shadcn-vue Typography 的语义变体，移除大段 margin、h2 边框与居中，收敛到紧凑字号。
const variantClasses: Record<TextVariant, string> = {
  h1: "text-2xl font-semibold tracking-tight text-balance",
  h2: "text-xl font-semibold tracking-tight",
  h3: "text-lg font-semibold tracking-tight",
  h4: "text-base font-semibold tracking-tight",
  section: "text-sm font-medium tracking-tight",
  subsection: "text-xs font-medium tracking-tight",
  body: "text-xs leading-relaxed",
  lead: "text-sm text-muted-foreground",
  large: "text-sm font-semibold",
  small: "text-xs font-medium leading-none",
  muted: "text-xs leading-relaxed text-muted-foreground",
  blockquote: "border-l-2 pl-4 text-xs leading-relaxed italic",
  list: "ml-4 list-disc text-xs leading-relaxed [&>li]:mt-1",
  inlineCode: "relative rounded-none bg-muted px-1 py-0.5 font-mono text-xs font-semibold",
};
</script>

<template>
  <component
    :is="as ?? variantTags[variant]"
    data-slot="text"
    v-bind="$attrs"
    :class="cn(variantClasses[variant], props.class)"
  >
    <slot />
  </component>
</template>
