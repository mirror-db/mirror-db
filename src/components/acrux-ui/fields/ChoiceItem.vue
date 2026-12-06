<script setup lang="ts">
import { computed, inject, type HTMLAttributes } from "vue";
import { cn } from "cn";
import { Badge } from "../../ui/badge";
import { ChoiceGroupKey } from "./choiceGroup";

defineOptions({ name: "ChoiceItem", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    label?: string;
    description?: string;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: undefined,
    description: undefined,
    disabled: false,
    class: undefined,
  },
);

const context = inject(ChoiceGroupKey);
if (!context) throw new Error("ChoiceItem must be used inside ChoiceGroup");
const group = context;

const selected = computed(() => group.isSelected(props.value));
const disabled = computed(() => group.disabled || props.disabled);
const multiple = computed(() => group.multiple);

function update(event: Event) {
  const checked = (event.target as HTMLInputElement).checked;
  group.update(props.value, checked);
}
</script>

<template>
  <Badge
    v-bind="$attrs"
    as="label"
    variant="outline"
    data-slot="choice-item"
    :data-selected="selected ? 'true' : undefined"
    class="choice-item h-6 px-3 py-1 leading-none cursor-pointer border-input/40 text-muted-foreground hover:border-input hover:text-foreground"
    :class="cn(disabled && 'pointer-events-none cursor-not-allowed opacity-50', props.class)"
  >
    <input
      class="sr-only"
      :type="multiple ? 'checkbox' : 'radio'"
      :name="group.name"
      :value="value"
      :checked="selected"
      :disabled="disabled"
      @change="update"
    >
    <slot :selected="selected" :disabled="disabled" :multiple="multiple">
      <span v-if="label">{{ label }}</span>
      <span v-if="description" class="font-normal text-muted-foreground">
        · {{ description }}
      </span>
    </slot>
  </Badge>
</template>

<style scoped>
.choice-item:has(input:checked) {
  border-color: var(--primary);
  background: color-mix(in oklab, var(--primary) 10%, transparent);
  box-shadow: inset 0 0 0 1px var(--primary);
  color: var(--foreground);
}

.choice-item:has(input:focus-visible) {
  outline: 2px solid var(--ring);
  outline-offset: 2px;
}
</style>
