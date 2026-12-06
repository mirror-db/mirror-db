<script setup lang="ts">
import { RouterLink } from "vue-router";
import { useFetch } from "@vueuse/core";
import { webRoutes } from "@server/web-routes";
import { PageEntry } from "@geektr.cloud/acrux-ui/page";
import { Card } from "@/components/acrux-ui/display";

interface AptIndex {
  sources: { name: string; path: string }[];
}

const { data, error, isFetching, execute } = useFetch(webRoutes.aptIndex.path).json<AptIndex>();
</script>

<template>
  <PageEntry
    title="APT source presets"
    description="Ready-to-use deb822 configurations, rendered through the current mirror origin."
    :items="data?.sources ?? null"
    :loading="isFetching"
    :error="error"
    empty-title="No source presets"
    empty-description="No APT preset is currently registered."
    @retry="execute()"
  >
    <Card
      title="Registered presets"
      :description="`${data?.sources.length ?? 0} configurations`"
    >
      <ul class="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        <li v-for="source in data?.sources ?? []" :key="source.path" class="min-w-0">
          <RouterLink
            :to="source.path"
            class="flex min-h-9 items-center break-all border border-transparent bg-muted/40 px-3 py-2 font-mono text-xs transition-colors hover:border-border hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            {{ source.name }}.sources
          </RouterLink>
        </li>
      </ul>
    </Card>
  </PageEntry>
</template>
