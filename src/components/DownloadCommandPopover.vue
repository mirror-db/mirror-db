<script setup lang="ts">
import { computed, useId } from "vue";
import { Button } from "@/components/ui/button";
import CopyCommandButton from "./CopyCommandButton.vue";
import { downloadCommands } from "@/lib/download-commands";

const props = defineProps<{ filename: string; url: string }>();
const popoverId = `download-actions-${useId()}`;
const commands = computed(() => downloadCommands(props.url));

// Popover is progressively enhanced; no polyfill is downloaded by browsers
// that already implement the native top-layer and light-dismiss behavior.
if (!Object.hasOwn(HTMLElement.prototype, "popover")) {
  void import("@oddbird/popover-polyfill");
}
</script>

<template>
  <Button
    type="button"
    variant="outline"
    size="xs"
    class="min-h-6 px-2 font-normal"
    :popovertarget="popoverId"
    :aria-controls="popoverId"
    :aria-label="`下载 ${filename}`"
  >下载</Button>
  <div :id="popoverId" popover="auto" class="download-command-popover border border-border bg-popover p-2 text-popover-foreground shadow-lg">
    <div class="flex items-center gap-2">
      <span class="text-xs whitespace-nowrap text-muted-foreground">Download By:</span>
      <div class="flex items-center gap-1">
        <CopyCommandButton
          v-for="name in (['curl', 'wget', 'axel'] as const)"
          :key="name"
          :command="name"
          :value="commands[name]"
          :filename="filename"
        />
      </div>
    </div>
  </div>
</template>

<style>
/* Unsupported anchor positioning keeps the UA's centered popover placement. */
@supports (position-area: block-end) {
  .download-command-popover {
    inset: auto;
    margin: 0;
    position-area: block-end span-inline-end;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
  }
}

/* The popover polyfill uses a class because it cannot implement :popover-open. */
[popover].download-command-popover:is(:popover-open, .\:popover-open) {
  display: block;
}

@supports not selector(:popover-open) {
  [popover].download-command-popover:not(.\:popover-open) {
    display: none;
  }
}
</style>
