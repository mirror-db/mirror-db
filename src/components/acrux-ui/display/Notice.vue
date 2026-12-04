<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { Component, HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { CircleAlert, CircleCheck, Info, TriangleAlert } from "@lucide/vue";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../ui/alert";
import { Icon } from "../base";

defineOptions({ name: "Notice", inheritAttrs: false });

type NoticeTone = "info" | "success" | "warning" | "error";

const props = withDefaults(
  defineProps<{
    tone?: NoticeTone;
    filled?: boolean;
    title?: string;
    role?: "status" | "alert";
    class?: HTMLAttributes["class"];
  }>(),
  {
    tone: "info",
    filled: false,
    title: undefined,
    role: undefined,
    class: undefined,
  },
);

const icons: Record<NoticeTone, Component> = {
  info: Info,
  success: CircleCheck,
  warning: TriangleAlert,
  error: CircleAlert,
};

// 状态色只落在边框、图标与标题，正文保持中性；filled 仅添加低透明度背景。
const toneClass: Record<NoticeTone, string> = {
  info: "border-info/30 [&>svg]:text-info [&>[data-slot=alert-title]]:text-info",
  success: "border-success/30 [&>svg]:text-success [&>[data-slot=alert-title]]:text-success",
  warning: "border-warning/30 [&>svg]:text-warning [&>[data-slot=alert-title]]:text-warning",
  error: "border-destructive/30 [&>svg]:text-destructive [&>[data-slot=alert-title]]:text-destructive",
};

const filledBackgroundClass: Record<NoticeTone, string> = {
  info: "bg-info/1",
  success: "bg-success/1",
  warning: "bg-warning/1",
  error: "bg-destructive/1",
};

const resolvedRole = computed(() => props.role ?? (props.tone === "error" ? "alert" : "status"));
const icon = computed(() => icons[props.tone]);
const backgroundClass = computed(() => (props.filled ? filledBackgroundClass[props.tone] : "bg-transparent"));
</script>

<template>
  <Alert
    v-bind="$attrs"
    :role="resolvedRole"
    :class="cn(toneClass[tone], backgroundClass, 'has-data-[slot=alert-action]:pr-2.5', props.class)"
  >
    <Icon :icon="icon" />
    <AlertTitle v-if="title">{{ title }}</AlertTitle>
    <AlertDescription v-if="$slots.default"><slot /></AlertDescription>
    <AlertAction v-if="$slots.actions" class="static col-start-2 mt-1 flex flex-wrap items-center justify-end gap-1">
      <slot name="actions" />
    </AlertAction>
  </Alert>
</template>
