<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { cn } from "cn";
import { Badge, type BadgeVariants } from "../../ui/badge";
import { EmptyValue } from "../base";

defineOptions({ name: "Route", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    to?: RouteLocationRaw | null;
    variant?: BadgeVariants["variant"] | "raw";
    class?: HTMLAttributes["class"];
  }>(),
  {
    to: undefined,
    variant: "raw",
    class: undefined,
  },
);

const target = computed<RouteLocationRaw>(() => props.to ?? "");
const hasTarget = computed(() => Boolean(props.to));
const isRaw = computed(() => props.variant === "raw");
const badgeVariant = computed(() => (props.variant === "raw" ? undefined : props.variant));
</script>

<template>
  <RouterLink
    v-if="hasTarget"
    v-bind="$attrs"
    :to="target"
    data-slot="route"
    :class="cn('inline-flex min-w-0 items-center', isRaw ? 'underline underline-offset-2' : '', props.class)"
  >
    <Badge v-if="!isRaw" as="span" :variant="badgeVariant" class="min-w-0">
      <slot><EmptyValue /></slot>
    </Badge>
    <slot v-else><EmptyValue /></slot>
  </RouterLink>
  <span
    v-else
    v-bind="$attrs"
    data-slot="route"
    :class="cn('text-muted-foreground inline-flex min-w-0 items-center', props.class)"
  >
    <slot><EmptyValue /></slot>
  </span>
</template>
