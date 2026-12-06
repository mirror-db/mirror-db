<script setup lang="ts">
import type { Component } from "vue";
import { RouterLink } from "vue-router";
import { Text } from "@geektr.cloud/acrux-ui/base";
import { Card } from "@/components/ui/card";

defineProps<{
  to: string;
  title: string;
  description: string;
  icon: Component;
}>();
</script>

<template>
  <RouterLink
    :to="to"
    class="group relative block outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
  >
    <Card size="sm" class="relative min-h-36 justify-end overflow-hidden transition-colors group-hover:bg-muted/50">
      <component
        :is="icon"
        :width="144"
        :height="144"
        class="pointer-events-none absolute -right-4 -top-4 opacity-10 transition-opacity group-hover:opacity-20"
        aria-hidden="true"
      />
      <div class="relative flex flex-col gap-1 px-4">
        <Text variant="section">{{ title }}</Text>
        <Text variant="muted" class="max-w-56">{{ description }}</Text>
      </div>
    </Card>
  </RouterLink>
</template>
