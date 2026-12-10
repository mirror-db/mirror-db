<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, getCurrentInstance, useAttrs } from "vue";
import { Plus, RotateCcw } from "@lucide/vue";
import { cn } from "cn";
import { Button } from "../../ui/button";
import { Text } from "../base";
import PageState from "./PageState.vue";
import { hasPageListener } from "./pageState";

defineOptions({ inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    title: string;
    description?: string;
    loading?: boolean;
    error?: unknown;
    items?: unknown[] | null;
    class?: HTMLAttributes["class"];
    createLabel?: string;
    refreshLabel?: string;
    retryLabel?: string;
    loadingLabel?: string;
    emptyTitle?: string;
    emptyDescription?: string;
    errorTitle?: string;
  }>(),
  {
    description: undefined,
    loading: false,
    error: undefined,
    items: undefined,
    class: undefined,
    createLabel: "新建",
    refreshLabel: "刷新",
    retryLabel: "重试",
    loadingLabel: "加载中",
    emptyTitle: "暂无数据",
    emptyDescription: undefined,
    errorTitle: "获取失败",
  },
);

const emit = defineEmits<{
  create: [];
  retry: [];
}>();

const attrs = useAttrs();
const instance = getCurrentInstance();

const hasError = computed(() => Boolean(props.error));
const isEmpty = computed(() => props.items?.length === 0);
const hasCreate = () => hasPageListener(instance, "create");
const hasRetry = () => hasPageListener(instance, "retry");
const stateListeners = () => ({
  onCreate: hasCreate() ? () => emit("create") : undefined,
  onRetry: hasRetry() ? () => emit("retry") : undefined,
});
</script>

<template>
  <section
    v-bind="attrs"
    data-slot="page-entry"
    :aria-busy="loading ? 'true' : undefined"
    :class="cn('mx-auto flex w-full min-w-0 max-w-5xl flex-col gap-4 px-4 py-8', props.class)"
  >
    <header data-slot="page-entry-header" class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
      <div class="min-w-0 flex-1">
        <Text variant="h1" class="break-words">{{ title }}</Text>
        <Text v-if="description" variant="lead" class="mt-1 break-words">
          {{ description }}
        </Text>
      </div>
      <div
        v-if="$slots.actions || hasCreate() || (hasRetry() && !loading && !hasError)"
        class="flex min-w-0 flex-wrap items-center justify-end gap-2"
      >
        <slot name="actions" />
        <span
          v-if="$slots.actions && (hasCreate() || (hasRetry() && !loading && !hasError))"
          class="mx-1 h-6 w-px bg-border"
          aria-hidden="true"
        />
        <Button
          v-if="hasRetry() && !loading && !hasError"
          variant="secondary"
          size="icon"
          :aria-label="refreshLabel"
          :title="refreshLabel"
          @click="emit('retry')"
        >
          <RotateCcw aria-hidden="true" />
        </Button>
        <Button v-if="hasCreate()" size="icon" :aria-label="createLabel" :title="createLabel" @click="emit('create')">
          <Plus aria-hidden="true" />
        </Button>
      </div>
    </header>

    <slot name="toolbar" />

    <PageState
      v-bind="stateListeners()"
      name="page-entry"
      :loading="loading"
      :error="error"
      :empty="isEmpty"
      :create-label="createLabel"
      :retry-label="retryLabel"
      :loading-label="loadingLabel"
      :empty-title="emptyTitle"
      :empty-description="emptyDescription"
      :error-title="errorTitle"
    >
      <template v-if="$slots.skeleton" #skeleton>
        <slot name="skeleton" />
      </template>
      <template v-if="$slots.error" #error>
        <slot name="error" />
      </template>
      <template v-if="$slots.empty" #empty>
        <slot name="empty" />
      </template>
      <slot />
    </PageState>
  </section>
</template>
