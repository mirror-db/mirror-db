<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { Component, HTMLAttributes } from "vue";
import { computed, useAttrs } from "vue";
import { cn } from "cn";

defineOptions({ name: "Icon" });

const props = withDefaults(
  defineProps<{
    icon: Component;
    size?: "xs" | "sm" | "md" | "lg";
    class?: HTMLAttributes["class"];
  }>(),
  {
    size: "sm",
    class: undefined,
  },
);

const sizeClass: Record<"xs" | "sm" | "md" | "lg", string> = {
  xs: "size-3",
  sm: "size-3.5",
  md: "size-4",
  lg: "size-5",
};

const attrs = useAttrs();

// 默认是装饰图标；调用方提供 aria-label / aria-labelledby 时升级为 informative image。
const labelled = computed(() => Boolean(attrs["aria-label"] || attrs["aria-labelledby"]));

const iconClass = computed(() => cn("shrink-0", sizeClass[props.size], props.class));
</script>

<template>
  <component
    :is="icon"
    data-slot="icon"
    :role="labelled ? 'img' : undefined"
    :aria-hidden="labelled ? undefined : 'true'"
    :class="iconClass"
  />
</template>
