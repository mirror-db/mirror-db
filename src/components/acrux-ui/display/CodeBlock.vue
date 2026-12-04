<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, ref, useId } from "vue";
import { cn } from "cn";
import { ChevronDown, ChevronRight } from "@lucide/vue";
import { CopyBtn, EmptyValue, IconBtn } from "../base";

defineOptions({ name: "CodeBlock", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value?: string | null;
    label?: string;
    copy?: boolean;
    collapsible?: boolean;
    defaultExpanded?: boolean;
    wrap?: boolean;
    maxHeight?: string;
    copyLabel?: string;
    expandLabel?: string;
    collapseLabel?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    value: undefined,
    label: undefined,
    copy: true,
    collapsible: false,
    defaultExpanded: false,
    wrap: true,
    maxHeight: "12rem",
    copyLabel: undefined,
    expandLabel: undefined,
    collapseLabel: undefined,
    class: undefined,
  },
);

const contentId = useId();
const expanded = ref(props.defaultExpanded);

const open = computed(() => !props.collapsible || expanded.value);
const hasValue = computed(() => Boolean(props.value));
const overlayCopy = computed(() => !props.collapsible && !props.label && props.copy && hasValue.value);

const toggleLabel = computed(() => {
  const action = expanded.value ? "收起" : "展开";
  const fallback = props.label ? `${action} ${props.label}` : `${action}代码`;
  return (expanded.value ? props.collapseLabel : props.expandLabel) ?? fallback;
});

const copyAccessibleLabel = computed(() => props.copyLabel ?? (props.label ? `复制 ${props.label}` : "复制代码"));
</script>

<template>
  <div v-bind="$attrs" data-slot="code-block" :class="cn('relative flex min-w-0 flex-col gap-1 text-xs', props.class)">
    <div v-if="!overlayCopy && (collapsible || label || (copy && hasValue))" class="flex min-w-0 items-center gap-1">
      <IconBtn
        v-if="collapsible"
        :icon="expanded ? ChevronDown : ChevronRight"
        size="icon-xs"
        :aria-label="toggleLabel"
        :aria-expanded="expanded"
        :aria-controls="open ? contentId : undefined"
        class="shrink-0"
        @click="expanded = !expanded"
      />
      <span v-if="label" class="min-w-0 truncate text-muted-foreground">{{ label }}</span>
      <CopyBtn v-if="copy && hasValue" :value="value ?? ''" :label="copyAccessibleLabel" class="ml-auto shrink-0" />
    </div>
    <CopyBtn
      v-if="overlayCopy"
      :value="value ?? ''"
      :label="copyAccessibleLabel"
      class="absolute top-1 right-1 z-10 bg-muted"
    />
    <pre
      v-if="open && hasValue"
      :id="contentId"
      tabindex="0"
      :style="{ maxHeight }"
      :class="
        cn(
          'overflow-auto border border-border bg-muted p-2 text-xs focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none',
          overlayCopy && 'pr-10',
        )
      "
    ><code :class="wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'">{{ value }}</code></pre>
    <EmptyValue v-else-if="open" :id="contentId" />
  </div>
</template>
