<script setup lang="ts">
import prettyBytes from "pretty-bytes";
import { computed } from "vue";
import { useRoute } from "vue-router";
import { useFetch } from "@vueuse/core";
import type { WebListEntryType } from "@server/pkgs/web-list/types";
import { EmptyValue, Text } from "@geektr.cloud/acrux-ui/base";
import { PageDetail } from "@geektr.cloud/acrux-ui/page";
import DownloadCommandPopover from "@/components/DownloadCommandPopover.vue";
import NotFoundPage from "./NotFoundPage.vue";
import { directoryEntryUrl } from "@/lib/download-commands";

interface DirectoryEntry {
  name: string;
  href: string;
  type: WebListEntryType;
  lastModified: string | null;
  size: number | null;
}

interface DirectoryDocument {
  path: string;
  entries: DirectoryEntry[];
}

const route = useRoute();
const path = computed(() => route.path.endsWith("/") ? route.path : `${route.path}/`);
const parentPath = computed(() => {
  const segments = path.value.replace(/\/+$/, "").split("/").filter(Boolean);
  return segments.length <= 1 ? "/" : `/${segments.slice(0, -1).join("/")}/`;
});
const dataUrl = computed(() => `${path.value}?format=json`);
const { data, error, isFetching, statusCode, execute } = useFetch(dataUrl, { refetch: true }).json<DirectoryDocument>();

function directoryTarget(href: string): string {
  const url = new URL(directoryEntryUrl(path.value, href));
  return `${url.pathname}${url.search}${url.hash}`;
}

function formatDate(value: string): string {
  return new Date(value).toISOString().slice(0, 16).replace("T", " ");
}

</script>

<template>
  <NotFoundPage v-if="statusCode === 404" />
  <PageDetail
    v-else
    :title="path"
    description="Browsable mirror directory"
    :back-to="parentPath"
    :loading="isFetching"
    :error="error"
    :empty="data?.entries.length === 0"
    empty-title="Empty directory"
    empty-description="This directory contains no files or subdirectories."
    @retry="execute()"
  >
    <div
      role="region"
      aria-label="Directory entries"
      tabindex="0"
      class="@container max-h-[70vh] overflow-auto border border-border bg-card focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
    >
      <table class="block w-full table-fixed border-collapse text-left text-sm @md:table">
        <caption class="sr-only">Directory listing for {{ path }}</caption>
        <thead class="hidden bg-muted/60 text-xs text-muted-foreground @md:sticky @md:top-0 @md:z-2 @md:table-header-group">
          <tr>
            <th scope="col" class="px-4 py-2 font-medium">Name</th>
            <th scope="col" class="w-44 px-4 py-2 font-medium">Modified (UTC)</th>
            <th scope="col" class="w-24 px-4 py-2 text-right font-medium">Size</th>
            <th scope="col" class="w-32 px-4 py-2 font-medium">Actions</th>
          </tr>
        </thead>
        <tbody class="block divide-y divide-border/60 @md:table-row-group">
          <tr
            v-for="entry in data?.entries ?? []"
            :key="entry.href"
            class="block transition-colors hover:bg-accent/30 @md:table-row"
          >
            <th scope="row" class="block px-4 py-3 font-normal @md:sticky @md:left-0 @md:z-1 @md:table-cell @md:bg-card @md:py-1">
              <RouterLink
                v-if="entry.type === 'directory'"
                :to="directoryTarget(entry.href)"
                class="flex min-h-8 items-center gap-2 py-1 underline decoration-border underline-offset-4 transition-colors hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
              >
                <span aria-hidden="true">📁</span>
                <span class="min-w-0 break-all">{{ entry.name }}/</span>
              </RouterLink>
              <span v-else class="flex min-h-8 items-center gap-2 py-1">
                <span aria-hidden="true">📄</span>
                <span class="min-w-0 break-all">{{ entry.name }}</span>
              </span>
            </th>
            <td class="flex items-center justify-between gap-4 px-4 py-2 text-xs tabular-nums text-muted-foreground @md:table-cell">
              <span class="@md:hidden">Modified</span>
              <time v-if="entry.lastModified" :datetime="entry.lastModified">{{ formatDate(entry.lastModified) }}</time>
              <EmptyValue v-else />
            </td>
            <td class="flex items-center justify-between gap-4 px-4 py-2 text-xs tabular-nums text-muted-foreground @md:table-cell @md:text-right">
              <span class="@md:hidden">Size</span>
              <span v-if="entry.size !== null">{{ prettyBytes(entry.size) }}</span>
              <EmptyValue v-else />
            </td>
            <td v-if="entry.type === 'file'" class="block px-3 py-3 @md:table-cell @md:py-1">
              <span class="mb-2 block text-xs text-muted-foreground @md:hidden">Actions</span>
              <DownloadCommandPopover
                :filename="entry.name"
                :url="directoryEntryUrl(path, entry.href)"
              />
            </td>
            <td v-else class="hidden @md:table-cell" />
          </tr>
        </tbody>
      </table>
    </div>
    <Text variant="muted" class="px-1">
      {{ data?.entries.length ?? 0 }} {{ data?.entries.length === 1 ? "item" : "items" }}
    </Text>
  </PageDetail>
</template>
