<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { cn } from "cn";

defineOptions({ name: "EmptyValue", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    class?: HTMLAttributes["class"];
  }>(),
  {
    class: undefined,
  },
);
</script>

<template>
  <span
    v-bind="$attrs"
    data-slot="empty-value"
    :class="cn('select-none cursor-not-allowed text-muted-foreground', props.class)"
  >
    <slot>—</slot>
  </span>
</template>
