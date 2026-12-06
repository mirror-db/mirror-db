<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";
import { useRoute } from "vue-router";
import { useIntervalFn, useTitle } from "@vueuse/core";
import { apiMirrorsPath } from "@server/web-routes";
import { Text } from "@geektr.cloud/acrux-ui/base";
import { Notice } from "@geektr.cloud/acrux-ui/display";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import { unknownHostRedirect } from "@/lib/not-found";

const props = withDefaults(defineProps<{ kind?: "path" | "host" }>(), { kind: "path" });
const route = useRoute();
const isUnknownHost = computed(() => props.kind === "host");
const host = window.location.hostname;
const seconds = ref(5);
const target = unknownHostRedirect(navigator.languages?.length ? navigator.languages : [navigator.language]);
const title = computed(() => isUnknownHost.value ? "404 — 未知域名" : "404 — 页面不存在");
const description = computed(() => isUnknownHost.value
  ? `${host} 不是 MirrorDB 的有效入口。`
  : `${route.path} 不是有效的页面或镜像资源。`);

useTitle(computed(() => `${title.value} | MirrorDB`));

const { pause } = useIntervalFn(() => {
  seconds.value -= 1;
  if (seconds.value > 0) return;
  pause();
  window.location.replace(target);
}, 1000, { immediate: isUnknownHost.value });

onBeforeUnmount(pause);
</script>

<template>
  <PageDetail :title="title" :description="description" back-to="/">
    <Notice v-if="isUnknownHost" tone="warning" title="即将离开当前域名">
      将在 <span aria-live="off">{{ seconds }}</span> 秒后继续。
      <a :href="target" class="font-medium underline underline-offset-4">立即继续</a>
    </Notice>
    <Notice v-else title="没有找到对应资源">
      可以返回首页，或查看
      <a :href="apiMirrorsPath" class="font-medium underline underline-offset-4">镜像列表 API</a>
      <Text as="span" variant="inlineCode" class="ml-1">{{ apiMirrorsPath }}</Text>。
    </Notice>
  </PageDetail>
</template>
