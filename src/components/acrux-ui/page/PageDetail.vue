<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, getCurrentInstance, useAttrs } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { RotateCcw } from "@lucide/vue";
import { cn } from "cn";
import { Button } from "../../ui/button";
import { Text } from "../base";
import BackButton from "./BackButton.vue";
import PageState from "./PageState.vue";
import { hasPageListener } from "./pageState";

defineOptions({ inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    title: string;
    description?: string;
    loading?: boolean;
    error?: unknown;
    empty?: boolean;
    class?: HTMLAttributes["class"];
    backTo?: RouteLocationRaw;
    backLabel?: string;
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
    empty: false,
    class: undefined,
    backTo: undefined,
    backLabel: undefined,
    retryLabel: "重试",
    loadingLabel: "加载中",
    emptyTitle: "暂无数据",
    emptyDescription: undefined,
    errorTitle: "获取失败",
  },
);

const emit = defineEmits<{
  retry: [];
}>();

const attrs = useAttrs();
const instance = getCurrentInstance();

const hasError = computed(() => Boolean(props.error));
const hasRetry = () => hasPageListener(instance, "retry");
const stateListeners = () => ({
  onRetry: hasRetry() ? () => emit("retry") : undefined,
});
</script>

<template>
  <section
    v-bind="attrs"
    data-slot="page-detail"
    :aria-busy="loading ? 'true' : undefined"
    :class="cn('mx-auto flex w-full min-w-0 max-w-5xl flex-col gap-4 px-4 py-8', props.class)"
  >
    <header data-slot="page-detail-header" class="flex flex-col gap-3">
      <BackButton class="self-start" :to="backTo" :label="backLabel" />
      <div class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div class="min-w-0 flex-1">
          <Text variant="h1" class="break-words">{{ title }}</Text>
          <Text v-if="description" variant="lead" class="mt-1 break-words">
            {{ description }}
          </Text>
        </div>
        <div
          v-if="$slots.actions || (hasRetry() && !loading && !hasError)"
          class="flex min-w-0 flex-wrap items-center justify-end gap-2"
        >
          <slot name="actions" />
          <span
            v-if="$slots.actions && hasRetry() && !loading && !hasError"
            class="mx-1 h-6 w-px bg-border"
            aria-hidden="true"
          />
          <Button
            v-if="hasRetry() && !loading && !hasError"
            variant="secondary"
            size="icon"
            :aria-label="retryLabel"
            :title="retryLabel"
            @click="emit('retry')"
          >
            <RotateCcw aria-hidden="true" />
          </Button>
        </div>
      </div>
    </header>

    <PageState
      v-bind="stateListeners()"
      name="page-detail"
      :loading="loading"
      :error="error"
      :empty="empty"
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
