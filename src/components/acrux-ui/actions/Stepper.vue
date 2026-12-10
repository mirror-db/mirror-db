<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { nextTick, ref, useId, watch } from "vue";
import { ChevronDown } from "@lucide/vue";
import { cn } from "cn";
import { Icon } from "../base";
import { canOpenStepperStep, continueStepperStep, getStepperStatus, openStepperStep } from "./stepper";
import type { StepperItem, StepperSlotProps, StepperState } from "./stepper";

defineOptions({ name: "Stepper", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    items: StepperItem[];
    class?: HTMLAttributes["class"];
  }>(),
  { class: undefined },
);

defineSlots<{ default?: (props: StepperSlotProps) => unknown }>();
const model = defineModel<StepperState>({ required: true });
const uid = useId();
const headingElements = ref<HTMLHeadingElement[]>([]);

const headingId = (index: number) => `${uid}-stepper-${index}-heading`;
const panelId = (index: number) => `${uid}-stepper-${index}-panel`;
const stepNumber = (index: number) => String(index + 1).padStart(2, "0");
const canOpen = (item: StepperItem) => canOpenStepperStep(model.value, item.id, props.items);
const status = (item: StepperItem) => getStepperStatus(model.value, item, props.items);

const setHeadingRef = (index: number, element: unknown) => {
  if (element instanceof HTMLHeadingElement) headingElements.value[index] = element;
  else delete headingElements.value[index];
};

const open = (item: StepperItem) => {
  const next = openStepperStep(model.value, item.id, props.items);
  if (next !== model.value) model.value = next;
};

const continueCurrent = () => {
  const next = continueStepperStep(model.value, props.items);
  if (next !== model.value) model.value = next;
};

watch(
  () => model.value.current,
  async (current) => {
    await nextTick();
    const index = props.items.findIndex((item) => item.id === current);
    if (index >= 0) headingElements.value[index]?.focus();
  },
);
</script>

<template>
  <div v-bind="$attrs" data-slot="stepper" :class="cn('grid w-full min-w-0 gap-3 sm:gap-4', props.class)">
    <div
      v-for="(item, index) in items"
      :key="item.id"
      data-slot="stepper-item"
      :data-step="item.id"
      :data-state="status(item)"
      class="min-w-0 border border-border bg-background"
    >
      <h2
        :id="headingId(index)"
        :ref="(element) => setHeadingRef(index, element)"
        :aria-current="model.current === item.id ? 'step' : undefined"
        tabindex="-1"
        class="scroll-m-4 text-xs font-medium tracking-tight focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <button
          type="button"
          class="min-h-8 w-full min-w-0 px-3 py-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset disabled:cursor-default disabled:opacity-60 sm:px-4"
          :aria-expanded="model.current === item.id"
          :aria-controls="panelId(index)"
          :disabled="!canOpen(item)"
          @click="open(item)"
        >
          <span class="grid min-w-0 grid-cols-[auto_auto_minmax(0,1fr)_auto] items-center gap-2">
            <span class="w-5 shrink-0 font-mono text-xs text-muted-foreground">{{ stepNumber(index) }}</span>
            <Icon
              :icon="ChevronDown"
              size="md"
              class="text-muted-foreground motion-safe:transition-transform"
              :class="model.current === item.id ? 'rotate-0' : '-rotate-90'"
            />
            <span class="min-w-0">
              <span class="block break-words">{{ item.title }}</span>
              <span
                v-if="model.current !== item.id && item.summary"
                class="mt-0.5 block truncate text-xs font-normal text-muted-foreground"
              >
                {{ item.summary }}
              </span>
            </span>
            <span v-if="model.current === item.id" class="shrink-0 text-xs font-normal text-muted-foreground">
              当前
            </span>
          </span>
        </button>
      </h2>

      <div
        v-if="model.current === item.id"
        :id="panelId(index)"
        data-slot="stepper-panel"
        class="min-w-0 border-t border-border p-4 sm:p-5"
      >
        <slot :item="item" :continue="continueCurrent" />
      </div>
    </div>
  </div>
</template>
