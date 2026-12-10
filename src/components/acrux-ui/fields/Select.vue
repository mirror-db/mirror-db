<!-- eslint-disable vue/multi-word-component-names, vue/no-reserved-component-names -->
<script setup lang="ts" generic="T, V extends AcceptableValue = AcceptableValue">
import { computed, nextTick, ref, type ComponentPublicInstance, type HTMLAttributes } from "vue";
import { X } from "@lucide/vue";
import type { AcceptableValue } from "reka-ui";
import type { AsyncStatus } from "@geektr.cloud/acrux-core";
import { Select as SelectRoot, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../../ui/select";
import { Skeleton } from "../../ui/skeleton";
import { IconBtn } from "../base";
import { cn } from "cn";
import FieldError from "./FieldError.vue";
import { useFieldAccessibility } from "./fieldAccessibility";

defineOptions({ name: "Select", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    items: T[];
    status?: AsyncStatus;
    preFilterFn?: (item: T) => boolean;
    transformFn?: (item: T) => { value: V; label: string };
    placeholder?: string;
    disabled?: boolean;
    clearable?: boolean;
    clearText?: string;
    errorText?: string;
    class?: HTMLAttributes["class"];
    id?: string;
  }>(),
  {
    status: () => ({ loading: false, error: null }),
    preFilterFn: undefined,
    transformFn: undefined,
    placeholder: "请选择",
    disabled: false,
    clearable: false,
    clearText: "清除选择",
    errorText: "加载选项失败",
    class: undefined,
    id: undefined,
  },
);

const selected = defineModel<V | null>({ default: null });

const defaultTransform = (item: T): { value: V; label: string } => {
  const option = item as { value?: V; label?: unknown } | null;
  return { value: option?.value as V, label: String(option?.label ?? "") };
};
// Resolve at render time so replacing transformFn after mount takes effect.
const toOption = (item: T): { value: V; label: string } => (props.transformFn ?? defaultTransform)(item);

const options = computed(() => {
  const list = props.preFilterFn ? props.items.filter(props.preFilterFn) : props.items;
  return list.map(toOption);
});

const loading = computed(() => props.status.loading);
const showClear = computed(() => props.clearable && selected.value != null && !props.disabled && !loading.value);
const { controlAttrs, rootAttrs, errorId, describedBy } = useFieldAccessibility(() => props.status.error);
const triggerRef = ref<ComponentPublicInstance | null>(null);

const clear = async () => {
  selected.value = null;
  await nextTick();
  const element = triggerRef.value?.$el;
  if (element instanceof HTMLElement) element.focus();
};
</script>

<template>
  <div data-slot="select-field" :class="cn('relative min-w-0 w-full', props.class)" v-bind="rootAttrs">
    <SelectRoot v-model="selected" :disabled="disabled || loading">
      <!-- Keep a labelled, disabled trigger while loading so external label[for] still resolves. -->
      <SelectTrigger
        :id="props.id"
        ref="triggerRef"
        :disabled="disabled || loading"
        v-bind="controlAttrs"
        :aria-describedby="describedBy"
        :class="
          cn('relative w-full *:data-[slot=select-value]:flex-1 [&_svg]:absolute [&_svg]:right-2', showClear && 'pr-14')
        "
      >
        <Skeleton v-if="loading" class="h-4 w-4/5" />
        <SelectValue v-else :placeholder="placeholder" />
      </SelectTrigger>
      <SelectContent>
        <SelectItem v-for="option in options" :key="String(option.value)" :value="option.value">
          {{ option.label }}
        </SelectItem>
      </SelectContent>
    </SelectRoot>
    <IconBtn
      v-if="showClear"
      :icon="X"
      type="button"
      size="icon-xs"
      class="absolute top-1 right-8 z-10 text-muted-foreground hover:text-foreground"
      :aria-label="clearText"
      :title="clearText"
      @click.stop="clear"
    />
    <FieldError v-if="status.error" :id="errorId" data-slot="select-error" class="mt-1">
      {{ errorText }}
    </FieldError>
  </div>
</template>
