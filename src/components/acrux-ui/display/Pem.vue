<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, onBeforeUnmount, ref, useId, watch } from "vue";
import { cn } from "cn";
import { Download, Eye, EyeClosed } from "@lucide/vue";
import { CopyBtn, EmptyValue, IconBtn, Text, VSeparator } from "../base";
import { pemFingerprints, type PemEncode } from "./pem";

defineOptions({ name: "Pem", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value?: string | null;
    expand?: boolean;
    copy?: boolean;
    download?: string;
    encode?: PemEncode;
    copyLabel?: string;
    copiedText?: string;
    copyFailedText?: string;
    downloadLabel?: string;
    expandLabel?: string;
    collapseLabel?: string;
    fingerprintErrorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    value: undefined,
    expand: false,
    copy: false,
    download: "",
    encode: "base64",
    copyLabel: "复制 PEM",
    copiedText: "已复制",
    copyFailedText: "复制失败",
    downloadLabel: "下载 PEM",
    expandLabel: "展开 PEM",
    collapseLabel: "收起 PEM",
    fingerprintErrorText: "指纹计算失败",
    class: undefined,
  },
);

const contentId = useId();
const visible = ref(props.expand);
watch(
  () => props.expand,
  (value) => {
    visible.value = value;
  },
);

const hashes = ref<{ label: string; fingerprint: string }[]>([]);
const fingerprintError = ref("");
let fingerprintRun = 0;

watch(
  [() => props.value, () => props.encode],
  async ([value, encode]) => {
    // 异步指纹可能乱序返回，用序号保证只有最新一次计算能写入结果。
    const run = ++fingerprintRun;
    fingerprintError.value = "";
    if (!value) {
      hashes.value = [];
      return;
    }
    try {
      const result = await pemFingerprints(value, encode);
      if (run === fingerprintRun) hashes.value = result;
    } catch (error) {
      if (run !== fingerprintRun) return;
      hashes.value = [];
      fingerprintError.value =
        error instanceof Error && error.message
          ? `${props.fingerprintErrorText}：${error.message}`
          : props.fingerprintErrorText;
    }
  },
  { immediate: true },
);

let downloadUrl = "";

const releaseDownloadUrl = (url: string) => {
  URL.revokeObjectURL(url);
  if (downloadUrl === url) downloadUrl = "";
};

const downloadFile = () => {
  if (!props.download || !props.value) return;
  const blob = new Blob([props.value], { type: "application/x-pem-file" });
  if (downloadUrl) releaseDownloadUrl(downloadUrl);
  downloadUrl = URL.createObjectURL(blob);
  const url = downloadUrl;
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = props.download;
  anchor.rel = "noopener";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // 让浏览器先开始下载再释放；闭包持有本次 URL，避免连点下载时释放后来的地址。
  setTimeout(() => releaseDownloadUrl(url), 1000);
};

const toggleLabel = computed(() => (visible.value ? props.collapseLabel : props.expandLabel));

onBeforeUnmount(() => {
  if (downloadUrl) releaseDownloadUrl(downloadUrl);
});
</script>

<template>
  <div v-bind="$attrs" data-slot="pem" :class="cn('flex min-w-0 flex-col gap-1 text-xs', props.class)">
    <template v-if="value">
      <div class="inline-flex min-w-0 items-center gap-1">
        <div class="flex min-w-0 flex-col">
          <Text
            v-for="(hash, index) in hashes"
            :key="`${hash.label}-${index}`"
            variant="inlineCode"
            class="truncate text-xs"
          >
            SHA256:{{ hash.fingerprint }}
          </Text>
          <span v-if="fingerprintError" role="alert" class="text-destructive text-xs">
            {{ fingerprintError }}
          </span>
        </div>
        <VSeparator />
        <CopyBtn
          v-if="copy"
          :value="value"
          :label="copyLabel"
          :copied-text="copiedText"
          :failed-text="copyFailedText"
        />
        <IconBtn
          v-if="download"
          :icon="Download"
          size="icon-xs"
          :aria-label="downloadLabel"
          class="shrink-0"
          @click="downloadFile"
        />
        <IconBtn
          :icon="visible ? Eye : EyeClosed"
          size="icon-xs"
          :aria-label="toggleLabel"
          :aria-expanded="visible"
          :aria-controls="visible ? contentId : undefined"
          class="shrink-0"
          @click="visible = !visible"
        />
      </div>
      <pre
        v-if="visible"
        :id="contentId"
        class="bg-muted border-border overflow-x-auto border p-2 text-xs"
      ><code class="whitespace-pre">{{ value }}</code></pre>
    </template>
    <EmptyValue v-else />
  </div>
</template>
