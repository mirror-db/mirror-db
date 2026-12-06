<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from "vue";
import { useTimeoutFn } from "@vueuse/core";
import { Button } from "@/components/ui/button";

const props = defineProps<{
  value: string;
  command: "wget" | "curl" | "axel";
  filename: string;
}>();

const failed = ref(false);
const feedback = ref("");
let lastFeedback = "";
const reset = useTimeoutFn(() => {
  feedback.value = "";
}, 2000, { immediate: false });
onBeforeUnmount(reset.stop);

async function onCopy() {
  failed.value = false;
  feedback.value = "";
  reset.stop();
  try {
    // writeText reports insecure-context and permission failures instead of the
    // ClipboardItem/legacy fallback silently turning them into success.
    await navigator.clipboard.writeText(props.value);
  } catch {
    failed.value = true;
  }
  let message = failed.value ? "复制失败" : "已复制";
  if (message === lastFeedback) message += "\u00a0";
  lastFeedback = message;
  await nextTick();
  feedback.value = message;
  reset.start();
}
</script>

<template>
  <span class="inline-flex items-center gap-1">
    <Button
      type="button"
      variant="secondary"
      size="xs"
      class="min-h-6 min-w-6 px-2 font-mono text-xs font-normal"
      :aria-label="`复制 ${command} 下载命令：${filename}`"
      @click="onCopy"
    >
      {{ command }}
    </Button>
    <span
      v-if="feedback"
      role="status"
      :class="failed ? 'text-xs text-destructive' : 'text-xs text-muted-foreground'"
    >{{ feedback }}</span>
  </span>
</template>
