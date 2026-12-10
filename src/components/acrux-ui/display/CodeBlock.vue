<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, ref, useId } from "vue";
import { ChevronDown, ChevronRight } from "@lucide/vue";
import { cn } from "cn";
import { CopyBtn, DownloadBtn, EmptyValue, Icon } from "../base";
import { useHighlightedCode } from "./useHighlightedCode";

defineOptions({ name: "CodeBlock", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value?: string | null;
    language?: string;
    label?: string;
    copy?: boolean;
    download?: boolean;
    downloadFilename?: string;
    downloadShowFilename?: boolean;
    collapsible?: boolean;
    defaultExpanded?: boolean;
    wrap?: boolean;
    maxHeight?: string;
    maxHighlightLength?: number;
    copyLabel?: string;
    downloadLabel?: string;
    expandLabel?: string;
    collapseLabel?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    value: undefined,
    language: undefined,
    label: undefined,
    copy: true,
    download: false,
    downloadFilename: "code.txt",
    downloadShowFilename: false,
    collapsible: false,
    defaultExpanded: false,
    wrap: true,
    maxHeight: "12rem",
    maxHighlightLength: 262_144,
    copyLabel: undefined,
    downloadLabel: undefined,
    expandLabel: undefined,
    collapseLabel: undefined,
    class: undefined,
  },
);

const contentId = useId();
const expanded = ref(props.defaultExpanded);
const highlightedLines = useHighlightedCode(
  () => props.value ?? "",
  () => props.language,
  () => props.maxHighlightLength,
);

const open = computed(() => !props.collapsible || expanded.value);
const hasValue = computed(() => Boolean(props.value));
const hasFilenameDownload = computed(() => props.download && props.downloadShowFilename);
const overlayActions = computed(
  () =>
    !props.collapsible &&
    !props.label &&
    (props.copy || props.download) &&
    hasValue.value &&
    !hasFilenameDownload.value,
);

const toggleLabel = computed(() => {
  const action = expanded.value ? "收起" : "展开";
  const fallback = props.label ? `${action} ${props.label}` : `${action}代码`;
  return (expanded.value ? props.collapseLabel : props.expandLabel) ?? fallback;
});

const copyAccessibleLabel = computed(() => props.copyLabel ?? (props.label ? `复制 ${props.label}` : "复制代码"));
const downloadAccessibleLabel = computed(
  () => props.downloadLabel ?? (props.label ? `下载 ${props.label}` : "下载代码"),
);
</script>

<template>
  <div v-bind="$attrs" data-slot="code-block" :class="cn('relative flex min-w-0 flex-col gap-1 text-xs', props.class)">
    <div
      v-if="!overlayActions && (collapsible || label || ((copy || download) && hasValue))"
      class="flex min-w-0 items-center gap-1"
    >
      <button
        v-if="collapsible"
        type="button"
        data-slot="code-block-toggle"
        class="flex min-w-0 flex-1 cursor-pointer items-center gap-1 self-stretch rounded-none px-1 py-0.5 text-left hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
        :aria-label="toggleLabel"
        :aria-expanded="expanded"
        :aria-controls="open ? contentId : undefined"
        @click="expanded = !expanded"
      >
        <Icon :icon="expanded ? ChevronDown : ChevronRight" size="xs" class="shrink-0" aria-hidden="true" />
        <span class="min-w-0 truncate text-muted-foreground">{{ label ?? toggleLabel }}</span>
      </button>
      <span v-else-if="label" class="min-w-0 truncate text-muted-foreground">{{ label }}</span>
      <span v-if="(copy || download) && hasValue" class="ml-auto flex shrink-0 items-center gap-1">
        <CopyBtn v-if="copy" :value="value ?? ''" :label="copyAccessibleLabel" />
        <DownloadBtn
          v-if="download"
          :value="value ?? ''"
          :filename="downloadFilename"
          :label="downloadAccessibleLabel"
          :show-filename="downloadShowFilename"
        />
      </span>
    </div>
    <div v-if="overlayActions" class="absolute top-1 right-1 z-10 flex items-center gap-1 bg-muted">
      <CopyBtn v-if="copy" :value="value ?? ''" :label="copyAccessibleLabel" />
      <DownloadBtn
        v-if="download"
        :value="value ?? ''"
        :filename="downloadFilename"
        :label="downloadAccessibleLabel"
        :show-filename="downloadShowFilename"
      />
    </div>
    <pre
      v-if="open && hasValue"
      :id="contentId"
      dir="ltr"
      tabindex="0"
      :style="{ maxHeight }"
      :class="
        cn(
          'overflow-auto border border-border bg-muted p-2 text-xs focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none',
          overlayActions && (copy && download ? 'pr-16' : 'pr-10'),
        )
      "
    ><code
      :class="cn(wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre', language && `language-${language}`)"
    ><template v-if="language"><span
      v-for="(line, lineIndex) in highlightedLines"
      :key="lineIndex"
      class="block min-h-lh"
    ><span
      v-for="(token, tokenIndex) in line"
      :key="tokenIndex"
      :style="token.htmlStyle"
      class="text-(--shiki-light) dark:text-(--shiki-dark)"
    >{{ token.content }}</span></span></template><template v-else>{{ value }}</template></code></pre>
    <EmptyValue v-else-if="open" :id="contentId" />
  </div>
</template>
