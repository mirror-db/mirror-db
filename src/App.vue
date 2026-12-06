<script setup lang="ts">
import { computed } from "vue";
import { RouterLink, RouterView } from "vue-router";
import { useFetch } from "@vueuse/core";
import { apiMirrorsPath } from "@server/web-routes";
import { Text } from "@geektr.cloud/acrux-ui/base";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import NotFoundPage from "@/views/NotFoundPage.vue";

// Navigation may be answered by the static SPA before the Worker sees a host.
// A non-navigation HEAD preserves the front door's hostname validation.
const { isFetching, statusCode } = useFetch(apiMirrorsPath, { method: "HEAD" });
const unknownHost = computed(() => statusCode.value === 404);
</script>

<template>
  <div class="flex min-h-screen flex-col">
    <header class="border-b border-border">
      <div class="mx-auto flex min-h-14 w-full max-w-5xl flex-wrap items-center justify-between gap-3 px-4">
        <Text variant="large">
          <RouterLink to="/" class="tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-ring">
            MirrorDB
          </RouterLink>
        </Text>
        <nav aria-label="主导航" class="flex items-center gap-4 text-xs">
          <RouterLink to="/" class="py-2 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" active-class="text-foreground">
            首页
          </RouterLink>
          <RouterLink to="/about" class="py-2 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" active-class="text-foreground">
            关于
          </RouterLink>
        </nav>
      </div>
    </header>

    <main class="min-w-0 flex-1">
      <NotFoundPage v-if="unknownHost" kind="host" />
      <PageDetail v-else-if="isFetching" title="MirrorDB" loading />
      <RouterView v-else />
    </main>
  </div>
</template>
