<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import { useId, type HTMLAttributes } from "vue";
import { cn } from "cn";
import { Card as ShadcnCard, CardContent, CardHeader } from "../../ui/card";
import { Text } from "../base";

defineOptions({ name: "Card", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    title?: string;
    description?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    title: undefined,
    description: undefined,
    class: undefined,
  },
);

const titleId = `${useId()}-card-title`;
</script>

<template>
  <ShadcnCard
    v-bind="$attrs"
    as="article"
    size="sm"
    :aria-labelledby="title || $slots.title ? titleId : undefined"
    :class="cn('min-w-0', props.class)"
  >
    <CardHeader v-if="title || description || $slots.title || $slots.description || $slots.actions">
      <Text v-if="title || $slots.title" :id="titleId" variant="section">
        <slot name="title">{{ title }}</slot>
      </Text>
      <Text v-if="description || $slots.description" variant="muted">
        <slot name="description">{{ description }}</slot>
      </Text>
      <div v-if="$slots.actions" data-slot="card-action" class="row-span-2 self-center">
        <slot name="actions" />
      </div>
    </CardHeader>
    <CardContent class="flex flex-col gap-4">
      <slot />
    </CardContent>
  </ShadcnCard>
</template>
