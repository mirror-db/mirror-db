<!-- eslint-disable vue/multi-word-component-names, vue/no-reserved-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { cn } from "cn";

defineOptions({ name: "Form", inheritAttrs: false });

const props = withDefaults(
  defineProps<{ class?: HTMLAttributes["class"] }>(),
  { class: undefined },
);
const emit = defineEmits<{ submit: [event: SubmitEvent] }>();
</script>

<template>
  <form
    v-bind="$attrs"
    data-slot="form"
    :class="cn('min-w-0', props.class)"
    @submit="emit('submit', $event)"
  >
    <slot />
  </form>
</template>
