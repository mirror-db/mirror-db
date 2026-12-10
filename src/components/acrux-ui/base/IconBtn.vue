<script setup lang="ts">
import type { AsTag } from "reka-ui";
import type { Component, HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { Button, type ButtonVariants } from "../../ui/button";
import Icon from "./Icon.vue";

defineOptions({ name: "IconBtn" });

const props = withDefaults(
  defineProps<{
    as?: AsTag | Component;
    asChild?: boolean;
    icon?: Component;
    variant?: ButtonVariants["variant"];
    size?: ButtonVariants["size"];
    disabled?: boolean;
    title?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    as: "button",
    variant: "ghost",
    size: "icon",
    icon: undefined,
    title: undefined,
    class: undefined,
  },
);

const isNativeButton = computed(() => !props.asChild && props.as === "button");
const iconSize = computed<"xs" | "sm" | "md" | "lg">(() => {
  if (props.size === "icon-xs") return "xs";
  if (props.size === "icon-sm") return "sm";
  if (props.size === "icon-lg") return "lg";
  return "md";
});
</script>

<template>
  <Button
    :as="as"
    :as-child="asChild"
    :variant="variant"
    :size="size"
    :disabled="disabled"
    :title="title"
    :type="isNativeButton ? 'button' : undefined"
    data-slot="icon-btn"
    :class="cn('cursor-pointer', props.class)"
  >
    <slot>
      <Icon v-if="icon" :icon="icon" :size="iconSize" />
    </slot>
  </Button>
</template>
