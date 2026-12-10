<script setup lang="ts">
import { computed, inject, useId, type HTMLAttributes } from "vue";
import { Check } from "@lucide/vue";
import { cn } from "cn";
import { Badge } from "../../ui/badge";
import { Icon } from "../base";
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
const inputId = `${useId()}-choice`;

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
    :for="inputId"
    variant="outline"
    data-slot="choice-item"
    :data-selected="selected ? 'true' : undefined"
    :class="
      cn(
        'choice-item relative h-6 cursor-pointer border-input/40 px-3 py-1 leading-none text-muted-foreground hover:border-input hover:text-foreground',
        disabled && 'pointer-events-none cursor-not-allowed opacity-50',
        props.class,
      )
    "
  >
    <input
      :id="inputId"
      class="sr-only"
      :type="multiple ? 'checkbox' : 'radio'"
      :name="group.name"
      :value="value"
      :checked="selected"
      :disabled="disabled"
      @change="update"
    />
    <Icon
      v-if="multiple && selected"
      :icon="Check"
      size="xs"
      class="pointer-events-none absolute -top-1 -right-1 bg-primary text-primary-foreground"
    />
    <slot :selected="selected" :disabled="disabled" :multiple="multiple">
      <span v-if="label">{{ label }}</span>
      <span v-if="description" class="font-normal text-muted-foreground">· {{ description }}</span>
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

@media (forced-colors: active) {
  .choice-item:has(input:checked),
  .choice-item:has(input:focus-visible) {
    outline: 2px solid Highlight;
  }
}
</style>
