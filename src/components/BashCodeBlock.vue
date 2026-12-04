<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, useId } from "vue";
import { cn } from "cn";
import { CopyBtn } from "@/components/acrux-ui/base";
import { highlightBash } from "@/lib/bash-highlight";

const props = withDefaults(
  defineProps<{
    value: string;
    label?: string;
    copyLabel?: string;
    wrap?: boolean;
    maxHeight?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: undefined,
    copyLabel: "复制 Bash 脚本",
    wrap: true,
    maxHeight: "12rem",
    class: undefined,
  },
);

const contentId = useId();
const highlighted = computed(() => highlightBash(props.value));
</script>

<template>
  <div
    data-slot="code-block"
    :class="cn('bash-code-block relative flex min-w-0 flex-col gap-1 text-xs', props.class)"
  >
    <div class="flex min-w-0 items-center gap-1">
      <span v-if="label" class="min-w-0 truncate text-muted-foreground">{{ label }}</span>
      <span class="ml-auto flex shrink-0 items-center gap-1">
        <CopyBtn :value="value" :label="copyLabel" />
      </span>
    </div>
    <pre
      :id="contentId"
      tabindex="0"
      :style="{ maxHeight }"
      class="overflow-auto border border-border bg-muted p-2 text-xs focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
    ><code
      class="language-bash"
      :class="wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'"
      v-html="highlighted"
    /></pre>
  </div>
</template>

<style>
.bash-code-block .hljs-keyword,
.bash-code-block .hljs-built_in,
.bash-code-block .hljs-selector-tag {
  color: var(--color-sky-700);
}
.bash-code-block .hljs-string,
.bash-code-block .hljs-attr,
.bash-code-block .hljs-attribute {
  color: var(--color-green-700);
}
.bash-code-block .hljs-variable,
.bash-code-block .hljs-template-variable {
  color: var(--color-violet-700);
}
.bash-code-block .hljs-number,
.bash-code-block .hljs-literal {
  color: var(--color-amber-700);
}
.bash-code-block .hljs-comment,
.bash-code-block .hljs-shebang {
  color: var(--muted-foreground);
  font-style: italic;
}
.dark .bash-code-block .hljs-keyword,
.dark .bash-code-block .hljs-built_in,
.dark .bash-code-block .hljs-selector-tag {
  color: var(--color-sky-300);
}
.dark .bash-code-block .hljs-string,
.dark .bash-code-block .hljs-attr,
.dark .bash-code-block .hljs-attribute {
  color: var(--color-green-300);
}
.dark .bash-code-block .hljs-variable,
.dark .bash-code-block .hljs-template-variable {
  color: var(--color-violet-300);
}
.dark .bash-code-block .hljs-number,
.dark .bash-code-block .hljs-literal {
  color: var(--color-amber-300);
}
</style>
