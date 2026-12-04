<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { onBeforeUnmount, onMounted, ref, useAttrs, watch } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { useRouter } from "vue-router";
import { ArrowLeft } from "@lucide/vue";
import { cn } from "cn";
import { Button } from "../../ui/button";

defineOptions({ inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    to?: RouteLocationRaw;
    label?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    to: undefined,
    label: "返回",
    class: undefined,
  },
);

const attrs = useAttrs();
const router = useRouter();
const canGoBack = ref(typeof window !== "undefined" && Boolean(window.history.state?.back));

const syncHistory = () => {
  if (typeof window === "undefined") return;
  canGoBack.value = Boolean(window.history.state?.back);
};

const go = () => {
  if (canGoBack.value) {
    router.back();
    return;
  }
  if (props.to) void router.push(props.to);
};

onMounted(() => {
  syncHistory();
  window.addEventListener("popstate", syncHistory);
});

onBeforeUnmount(() => {
  window.removeEventListener("popstate", syncHistory);
});

watch(
  () => router.currentRoute.value.fullPath,
  () => syncHistory(),
  { flush: "post" },
);
</script>

<template>
  <Button
    v-bind="attrs"
    variant="ghost"
    size="sm"
    :disabled="!canGoBack && !to"
    :class="cn('shrink-0', props.class)"
    @click="go"
  >
    <ArrowLeft aria-hidden="true" />
    <slot>{{ label }}</slot>
  </Button>
</template>
