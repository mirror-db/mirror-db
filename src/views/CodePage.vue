<script setup lang="ts">
import { computed } from "vue";
import { useRoute } from "vue-router";
import { useFetch } from "@vueuse/core";
import { webRoutes } from "@server/web-routes";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import { CodeBlock } from "@/components/acrux-ui/display";

const route = useRoute();
const resourceUrl = computed(() => route.fullPath);
const { data, error, isFetching, execute } = useFetch(resourceUrl, { refetch: true }).text();

const filename = computed(() => route.path.split("/").pop() || "code.txt");
const language = computed(() => typeof route.meta.language === "string" ? route.meta.language : undefined);
const backTo = computed(() => route.name === webRoutes.aptSource.name ? webRoutes.aptIndex.path : "/");
</script>

<template>
  <PageDetail
    :title="filename"
    :description="route.path"
    :back-to="backTo"
    :loading="isFetching"
    :error="error"
    :empty="data === ''"
    empty-title="Empty resource"
    empty-description="The upstream resource exists but contains no text."
    @retry="execute()"
  >
    <CodeBlock
      :value="data ?? ''"
      :language="language"
      :download="true"
      :download-filename="filename"
      :collapsible="false"
      max-height="70vh"
    />
  </PageDetail>
</template>
