<script setup lang="ts" generic="T extends string | string[] | null">
import { computed, provide, type HTMLAttributes } from "vue";
import { cn } from "cn";
import { ChoiceGroupKey } from "./choiceGroup";

defineOptions({ name: "ChoiceGroup", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    multiple?: boolean;
    framed?: boolean;
    name: string;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
  }>(),
  {
    multiple: false,
    framed: false,
    disabled: false,
    class: undefined,
  },
);

const model = defineModel<T>({ required: true });
const selectedValues = computed<string[]>(() => (Array.isArray(model.value) ? model.value : []));

provide(ChoiceGroupKey, {
  get multiple() {
    return props.multiple;
  },
  get name() {
    return props.name;
  },
  get disabled() {
    return props.disabled;
  },
  isSelected(value) {
    return props.multiple ? selectedValues.value.includes(value) : model.value === value;
  },
  update(value, checked) {
    if (!props.multiple) {
      if (checked) model.value = value as T;
      return;
    }

    const next = new Set(selectedValues.value);
    if (checked) next.add(value);
    else next.delete(value);
    model.value = [...next] as T;
  },
});
</script>

<template>
  <div
    v-bind="$attrs"
    data-slot="choice-group"
    :data-multiple="multiple ? 'true' : undefined"
    :data-framed="framed ? 'true' : undefined"
    :class="
      cn('flex min-w-0 flex-wrap items-center gap-2', framed && 'border border-border bg-card/30 p-1.5', props.class)
    "
  >
    <slot />
  </div>
</template>
