<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { CircleAlert, RotateCcw } from "@lucide/vue";
import { cn } from "cn";
import { Button } from "../../ui/button";
import { Icon } from "../base";

defineOptions({ name: "AsyncError", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    error?: unknown;
    title?: string;
    retryLabel?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    error: undefined,
    title: "加载失败",
    retryLabel: "重试",
    class: undefined,
  },
);

const emit = defineEmits<{
  retry: [];
}>();

const errorMessage = computed(() => {
  if (props.error === undefined || props.error === null) return "";
  return props.error instanceof Error ? props.error.message : String(props.error);
});
</script>

<template>
  <div
    v-bind="$attrs"
    data-slot="async-error"
    role="alert"
    :class="
      cn('flex min-w-0 flex-col items-start gap-2 border-l-2 border-destructive/40 py-1 pl-3 text-xs', props.class)
    "
  >
    <div class="flex items-center gap-1.5 font-medium text-destructive">
      <Icon :icon="CircleAlert" size="sm" aria-hidden="true" />
      <span>{{ title }}</span>
    </div>
    <p v-if="errorMessage" class="text-muted-foreground">{{ errorMessage }}</p>
    <Button type="button" variant="outline" size="sm" @click="emit('retry')">
      <RotateCcw aria-hidden="true" />
      {{ retryLabel }}
    </Button>
  </div>
</template>
