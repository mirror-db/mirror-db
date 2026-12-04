<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { cn } from "cn";
import { Separator } from "../../ui/separator";

defineOptions({ name: "VSeparator", inheritAttrs: false });

const props = defineProps<{
  class?: HTMLAttributes["class"];
}>();
</script>

<template>
  <Separator
    v-bind="$attrs"
    as="span"
    orientation="vertical"
    data-slot="v-separator"
    :class="cn('mx-1', props.class)"
  />
</template>
