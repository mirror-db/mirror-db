<script setup lang="ts" generic="T">
import { computed, ref, useId, watch, type HTMLAttributes } from "vue";
import { Pencil, SquareCheck, Trash2 } from "@lucide/vue";
import type { AsyncStatus } from "@geektr.cloud/acrux-core";
import { Icon, IconBtn, Text } from "../base";
import { Input } from "../../ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "../../ui/popover";
import { Skeleton } from "../../ui/skeleton";
import { cn } from "cn";
import FieldError from "./FieldError.vue";
import { useFieldAccessibility } from "./fieldAccessibility";

defineOptions({ name: "EntitySelect", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    items: T[];
    status?: AsyncStatus;
    preFilterFn?: (item: T) => boolean;
    transformFn: (item: T) => { id: string; searchText: string; title: string; summary?: string };
    placeholder?: string;
    editable?: boolean;
    cleanupEnabled?: boolean;
    searchLabel?: string;
    searchPlaceholder?: string;
    selectAllText?: string;
    cleanupText?: string;
    emptyText?: string;
    errorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    preFilterFn: undefined,
    status: () => ({ loading: false, error: null }),
    placeholder: "未选择",
    editable: true,
    cleanupEnabled: true,
    searchLabel: "搜索候选项",
    searchPlaceholder: "搜索…",
    selectAllText: "全选当前结果",
    cleanupText: "清理失效项",
    emptyText: "无匹配结果",
    errorText: "加载候选项失败",
    class: undefined,
  },
);

const model = defineModel<string[]>({ default: () => [] });

const search = ref("");
const open = ref(false);
const searchId = `${useId()}-search`;
const { controlAttrs, rootAttrs, errorId, describedBy } = useFieldAccessibility(() => props.status.error);

const loading = computed(() => props.status.loading);
const hasItems = computed(() => props.items.length > 0);

const transformedAll = computed(() => props.items.map((item) => ({ item, ...props.transformFn(item) })));
const transformed = computed(() =>
  props.preFilterFn ? transformedAll.value.filter((entry) => props.preFilterFn?.(entry.item)) : transformedAll.value,
);

const filtered = computed(() => {
  const term = search.value.trim().toLowerCase();
  if (!term) return transformed.value;
  return transformed.value.filter((entry) => entry.searchText.toLowerCase().includes(term));
});

// Stale means absent from the full item set, not merely hidden by search or preFilterFn.
const knownIds = computed(() => new Set(transformedAll.value.map((entry) => entry.id)));
const staleIds = computed(() => model.value.filter((id) => !knownIds.value.has(id)));

const selectedSet = computed(() => new Set(model.value));
const labelById = computed(() => new Map(transformedAll.value.map((entry) => [entry.id, entry.title])));
const selectedEntries = computed(() =>
  model.value.map((id) => ({ id, label: labelById.value.get(id) || id.slice(0, 8) })),
);

const showCleanup = computed(
  () => props.editable && props.cleanupEnabled && !props.status.error && staleIds.value.length > 0,
);

const toggle = (id: string) => {
  const next = new Set(model.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  model.value = [...next];
};

const selectAll = () => {
  const next = new Set(model.value);
  for (const entry of filtered.value) next.add(entry.id);
  model.value = [...next];
};

const cleanupStale = () => {
  model.value = model.value.filter((id) => knownIds.value.has(id));
};

// A closed popover should not keep a stale search term for the next open.
watch(open, (isOpen) => {
  if (!isOpen) search.value = "";
});

// The popover is not rendered without items; reset its transient state so it reopens clean.
watch(hasItems, (value) => {
  if (value) return;
  open.value = false;
  search.value = "";
});
</script>

<template>
  <div data-slot="entity-select" :class="cn('min-w-0 flex-1', props.class)" v-bind="rootAttrs">
    <Skeleton v-if="loading" class="h-7 w-full" />
    <template v-else>
      <div
        v-if="!editable"
        data-slot="entity-select-readonly"
        role="group"
        v-bind="controlAttrs"
        :aria-describedby="describedBy"
        class="flex max-h-[3.25rem] w-full min-w-0 flex-wrap items-center gap-1 overflow-y-auto"
      >
        <template v-if="selectedEntries.length">
          <span
            v-for="entry in selectedEntries"
            :key="entry.id"
            class="block max-w-full min-w-0 truncate rounded-none bg-muted px-1.5 py-0.5 text-xs text-foreground"
          >
            {{ entry.label }}
          </span>
        </template>
        <span v-else class="text-xs text-muted-foreground">{{ placeholder }}</span>
      </div>
      <div
        v-else-if="!hasItems"
        data-slot="entity-select-static"
        role="group"
        v-bind="controlAttrs"
        :aria-describedby="describedBy"
        class="flex max-h-[3.25rem] min-h-7 w-full min-w-0 flex-wrap items-center gap-1 overflow-y-auto rounded-none border border-input bg-transparent pr-1.5 pl-2.5 py-0.5 text-left text-xs dark:bg-input/30"
      >
        <template v-if="selectedEntries.length">
          <span
            v-for="entry in selectedEntries"
            :key="entry.id"
            class="block max-w-full min-w-0 truncate rounded-none bg-muted px-1.5 py-0.5 text-xs text-foreground"
          >
            {{ entry.label }}
          </span>
        </template>
        <span v-else class="text-xs text-muted-foreground">{{ placeholder }}</span>
      </div>
      <Popover v-else v-model:open="open">
        <PopoverTrigger as-child>
          <button
            type="button"
            data-slot="entity-select-trigger"
            v-bind="controlAttrs"
            :aria-describedby="describedBy"
            class="flex max-h-[3.25rem] min-h-7 w-full min-w-0 flex-wrap items-center gap-1 overflow-y-auto rounded-none border border-input bg-transparent pr-1.5 pl-2.5 py-0.5 text-left text-xs transition-colors outline-none hover:bg-muted/50 focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-input/30 dark:hover:bg-input/50"
          >
            <template v-if="selectedEntries.length">
              <span
                v-for="entry in selectedEntries"
                :key="entry.id"
                class="block max-w-full min-w-0 truncate rounded-none bg-muted px-1.5 py-0.5 text-xs text-foreground"
              >
                {{ entry.label }}
              </span>
            </template>
            <span v-else class="text-xs text-muted-foreground">{{ placeholder }}</span>
            <Icon :icon="Pencil" size="xs" class="text-muted-foreground" aria-hidden="true" />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          side="bottom"
          class="flex max-h-80 w-80 max-w-[calc(100vw_-_2rem)] flex-col overflow-hidden"
        >
          <div class="flex items-center gap-1">
            <label :for="searchId" class="sr-only">{{ searchLabel }}</label>
            <Input
              :id="searchId"
              v-model="search"
              class="h-6 min-w-0 flex-1 text-xs"
              :placeholder="searchPlaceholder"
            />
            <IconBtn
              :icon="SquareCheck"
              type="button"
              size="icon-xs"
              class="shrink-0"
              :aria-label="selectAllText"
              :title="selectAllText"
              :disabled="filtered.length === 0"
              @click="selectAll"
            />
          </div>
          <div class="min-h-0 flex-1 overflow-y-auto">
            <Text
              v-if="filtered.length === 0"
              variant="muted"
              data-slot="entity-select-empty"
              class="px-1 py-3 text-center text-xs text-muted-foreground"
            >
              {{ emptyText }}
            </Text>
            <label
              v-for="entry in filtered"
              :key="entry.id"
              data-slot="entity-select-option"
              class="flex min-h-6 min-w-0 cursor-pointer items-start gap-2 px-1 py-1 text-left hover:bg-accent"
            >
              <input
                type="checkbox"
                class="mt-0.5 size-3.5 shrink-0 cursor-pointer rounded-none accent-primary"
                :checked="selectedSet.has(entry.id)"
                @change="toggle(entry.id)"
              />
              <span class="flex min-w-0 flex-col">
                <span class="truncate text-xs">{{ entry.title }}</span>
                <span v-if="entry.summary" class="truncate text-xs text-muted-foreground">{{ entry.summary }}</span>
              </span>
            </label>
          </div>
        </PopoverContent>
      </Popover>
      <Text
        v-if="!hasItems && !status.error"
        variant="muted"
        data-slot="entity-select-no-items"
        class="mt-1 text-xs text-muted-foreground"
      >
        {{ emptyText }}
      </Text>
      <button
        v-if="showCleanup"
        type="button"
        data-slot="entity-select-cleanup"
        class="mt-1 inline-flex min-h-6 items-center gap-0.5 text-xs text-destructive hover:underline"
        @click="cleanupStale"
      >
        <Icon :icon="Trash2" size="xs" aria-hidden="true" />
        {{ cleanupText }}
      </button>
    </template>
    <FieldError v-if="status.error" :id="errorId" data-slot="entity-select-error" class="mt-1">
      {{ errorText }}
    </FieldError>
  </div>
</template>
