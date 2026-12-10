<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { Download } from "@lucide/vue";
import { cn } from "cn";
import { Button } from "../../ui/button";
import Icon from "./Icon.vue";
import IconBtn from "./IconBtn.vue";

defineOptions({ name: "DownloadBtn", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    filename: string;
    label?: string;
    mimeType?: string;
    showFilename?: boolean;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: "下载",
    mimeType: "text/plain;charset=utf-8",
    showFilename: false,
    disabled: false,
    class: undefined,
  },
);

function onDownload() {
  if (props.disabled || !props.value || !props.filename) return;
  const url = URL.createObjectURL(new Blob([props.value], { type: props.mimeType }));
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = props.filename;
  anchor.hidden = true;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
</script>

<template>
  <span data-slot="download-btn" :class="cn('inline-flex items-center gap-1', props.class)">
    <IconBtn
      v-if="!showFilename"
      v-bind="$attrs"
      :icon="Download"
      :aria-label="label"
      :disabled="disabled || !value || !filename"
      size="icon-xs"
      class="shrink-0"
      @click="onDownload"
    />
    <Button
      v-else
      v-bind="$attrs"
      type="button"
      variant="ghost"
      size="xs"
      class="font-normal"
      :aria-label="label"
      :disabled="disabled || !value || !filename"
      @click="onDownload"
    >
      <Icon :icon="Download" size="xs" aria-hidden="true" />
      <span class="text-xs">{{ filename }}</span>
    </Button>
  </span>
</template>
