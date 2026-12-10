<script setup lang="ts">
import { computed, getCurrentInstance } from "vue";
import { FileX, Inbox, Plus, RotateCcw } from "@lucide/vue";
import { Button } from "../../ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "../../ui/empty";
import { Skeleton } from "../../ui/skeleton";
import { hasPageListener, resolvePageErrorMessage } from "./pageState";

const props = withDefaults(
  defineProps<{
    name: "page-entry" | "page-detail";
    loading?: boolean;
    error?: unknown;
    empty?: boolean;
    createLabel?: string;
    retryLabel: string;
    loadingLabel: string;
    emptyTitle: string;
    emptyDescription?: string;
    errorTitle: string;
  }>(),
  {
    loading: false,
    error: undefined,
    empty: false,
    createLabel: "新建",
    emptyDescription: undefined,
  },
);

const emit = defineEmits<{
  create: [];
  retry: [];
}>();

const instance = getCurrentInstance();
const hasError = computed(() => Boolean(props.error));
const errorMessage = computed(() => resolvePageErrorMessage(props.error));
const hasCreate = () => hasPageListener(instance, "create");
const hasRetry = () => hasPageListener(instance, "retry");
</script>

<template>
  <div v-if="loading" :data-slot="`${name}-loading`" class="min-w-0">
    <span role="status" class="sr-only">{{ loadingLabel }}</span>
    <slot name="skeleton">
      <div v-if="name === 'page-entry'" aria-hidden="true" class="flex flex-col gap-2">
        <Skeleton class="h-9 w-full" />
        <Skeleton v-for="i in 3" :key="i" class="h-12 w-full" />
      </div>
      <div v-else aria-hidden="true" class="flex flex-col gap-2">
        <Skeleton class="h-8 w-1/3" />
        <Skeleton v-for="i in 4" :key="i" class="h-5 w-full" />
      </div>
    </slot>
  </div>

  <div v-else-if="hasError" :data-slot="`${name}-error`" role="alert" class="min-w-0">
    <slot name="error">
      <Empty class="py-16">
        <EmptyHeader>
          <EmptyMedia>
            <FileX class="size-10 text-muted-foreground" aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{{ errorTitle }}</EmptyTitle>
          <EmptyDescription v-if="errorMessage" class="text-destructive">
            {{ errorMessage }}
          </EmptyDescription>
        </EmptyHeader>
        <EmptyContent v-if="hasRetry()">
          <Button variant="secondary" @click="emit('retry')">
            <RotateCcw aria-hidden="true" />
            {{ retryLabel }}
          </Button>
        </EmptyContent>
      </Empty>
    </slot>
  </div>

  <div v-else-if="empty" :data-slot="`${name}-empty`" class="min-w-0">
    <slot name="empty">
      <Empty class="py-16">
        <EmptyHeader>
          <EmptyMedia>
            <Inbox class="size-10 text-muted-foreground" aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{{ emptyTitle }}</EmptyTitle>
          <EmptyDescription v-if="emptyDescription">{{ emptyDescription }}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent v-if="hasCreate()">
          <Button variant="secondary" @click="emit('create')">
            <Plus aria-hidden="true" />
            {{ createLabel }}
          </Button>
        </EmptyContent>
      </Empty>
    </slot>
  </div>

  <div
    v-else
    :data-slot="`${name}-content`"
    class="min-w-0"
    :class="name === 'page-detail' ? 'flex flex-col gap-4' : undefined"
  >
    <slot />
  </div>
</template>
