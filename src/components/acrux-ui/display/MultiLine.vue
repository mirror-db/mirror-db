<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed } from "vue";
import { cn } from "cn";
import { EmptyValue, Text } from "../base";

defineOptions({ name: "MultiLine", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value?: string | null;
    class?: HTMLAttributes["class"];
  }>(),
  {
    value: undefined,
    class: undefined,
  },
);

// 空串或纯空白不产生空段落，直接落到统一的 — 空值。
const lines = computed(() => (props.value?.trim() ? props.value.split("\n") : []));
</script>

<template>
  <div v-bind="$attrs" data-slot="multi-line" :class="cn('flex flex-col gap-1 text-xs', props.class)">
    <Text v-for="(line, index) in lines" :key="index" class="break-words whitespace-pre-wrap">{{ line }}</Text>
    <EmptyValue v-if="!lines.length" />
  </div>
</template>
