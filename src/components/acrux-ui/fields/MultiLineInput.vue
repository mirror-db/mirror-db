<script setup lang="ts">
import { nextTick, ref, useId, watch, type HTMLAttributes } from "vue";
import { Plus, X } from "@lucide/vue";
import { Input } from "../../ui/input";
import { Button } from "../../ui/button";
import { IconBtn } from "../base";
import { cn } from "cn";

defineOptions({ name: "MultiLineInput" });

const props = withDefaults(
  defineProps<{
    placeholder?: string;
    addText?: string;
    rowLabel?: (index: number) => string;
    removeLabel?: (index: number) => string;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
  }>(),
  {
    placeholder: "",
    addText: "添加",
    rowLabel: (index: number) => `第 ${index + 1} 行`,
    removeLabel: (index: number) => `删除第 ${index + 1} 行`,
    disabled: false,
    class: undefined,
  },
);

const model = defineModel<string[]>({ default: () => [] });

type Row = { id: string; value: string };

const uid = useId();
let sequence = 0;
const nextId = () => `${uid}-row-${++sequence}`;
const rows = ref<Row[]>([]);
const rowRefs = new Map<string, HTMLDivElement>();

const setRowRef = (id: string, el: unknown) => {
  const node = el as HTMLDivElement | null;
  if (node) rowRefs.set(id, node);
  else rowRefs.delete(id);
};

watch(
  model,
  (values) => {
    if (values.length === rows.value.length && values.every((value, index) => value === rows.value[index]?.value)) {
      return;
    }
    rows.value = values.map((value, index) => ({ id: rows.value[index]?.id ?? nextId(), value }));
  },
  { immediate: true },
);

const commit = (next: Row[]) => {
  rows.value = next;
  model.value = next.map((row) => row.value);
};

const addLine = () => {
  commit([...rows.value, { id: nextId(), value: "" }]);
};

const removeLine = (index: number) => {
  commit(rows.value.filter((_, rowIndex) => rowIndex !== index));
};

const setLine = (index: number, value: string | number) => {
  commit(rows.value.map((row, rowIndex) => (rowIndex === index ? { ...row, value: String(value) } : row)));
};

const focusInput = async (id: string, moveCaretToEnd = false) => {
  await nextTick();
  const input = rowRefs.get(id)?.querySelector("input");
  if (!input) return;
  input.focus();
  if (moveCaretToEnd) {
    const position = input.value.length;
    input.setSelectionRange(position, position);
  }
};

const insertAfter = (index: number) => {
  const row: Row = { id: nextId(), value: "" };
  commit([...rows.value.slice(0, index + 1), row, ...rows.value.slice(index + 1)]);
  void focusInput(row.id);
};

const onEnter = (index: number, event: KeyboardEvent) => {
  if (event.isComposing) return;
  event.preventDefault();
  insertAfter(index);
};

const onBackspace = (index: number, event: KeyboardEvent) => {
  if (event.isComposing) return;
  const target = event.target as HTMLInputElement | null;
  if (!target || target.value.length > 0 || index <= 0) return;
  event.preventDefault();
  const previous = rows.value[index - 1];
  commit(rows.value.filter((_, rowIndex) => rowIndex !== index));
  if (previous) void focusInput(previous.id, true);
};

const onKeydown = (index: number, event: KeyboardEvent) => {
  if (event.key === "Enter") onEnter(index, event);
  else if (event.key === "Backspace") onBackspace(index, event);
};
</script>

<template>
  <div data-slot="multi-line-input" :class="cn('flex flex-col gap-2.5', props.class)">
    <div
      v-for="(row, index) in rows"
      :key="row.id"
      :ref="(el) => setRowRef(row.id, el)"
      data-slot="multi-line-input-row"
      class="flex min-w-0 items-stretch"
    >
      <Input
        :id="row.id"
        :model-value="row.value"
        :placeholder="placeholder"
        :disabled="disabled"
        :aria-label="props.rowLabel(index)"
        class="min-w-0 flex-1 focus-visible:relative focus-visible:z-10 focus-visible:border-ring focus-visible:bg-accent/60 focus-visible:ring-0 dark:focus-visible:bg-accent/40"
        @update:model-value="(value) => setLine(index, value)"
        @keydown="onKeydown(index, $event)"
      />
      <IconBtn
        :icon="X"
        type="button"
        variant="outline"
        size="icon"
        class="-ml-px w-8 shrink-0 border-input bg-background text-destructive hover:bg-destructive/10 hover:text-destructive focus-visible:z-10 dark:bg-input/30 dark:hover:bg-destructive/20"
        :aria-label="props.removeLabel(index)"
        :title="props.removeLabel(index)"
        :disabled="disabled"
        @click="removeLine(index)"
      />
    </div>

    <Button type="button" variant="outline" size="sm" class="mt-1 w-fit" :disabled="disabled" @click="addLine">
      <Plus class="size-4" aria-hidden="true" />
      {{ addText }}
    </Button>
  </div>
</template>
