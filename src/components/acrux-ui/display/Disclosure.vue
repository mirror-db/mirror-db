<!-- eslint-disable vue/multi-word-component-names -->
<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { cn } from "cn";
import { ChevronDown } from "@lucide/vue";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "../../ui/collapsible";
import { Icon } from "../base";

defineOptions({ name: "Disclosure", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    summary: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    class: undefined,
  },
);

const open = defineModel<boolean>("open", { default: false });
</script>

<template>
  <Collapsible
    v-model:open="open"
    data-slot="disclosure"
    v-bind="$attrs"
    :class="cn('rounded-none border border-border text-xs', props.class)"
  >
    <CollapsibleTrigger
      class="flex min-h-7 w-full items-center gap-1 px-2 py-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset"
    >
      <Icon
        :icon="ChevronDown"
        size="xs"
        :class="cn('text-muted-foreground motion-safe:transition-transform', open && '-rotate-180')"
      />
      <span class="min-w-0 flex-1">{{ summary }}</span>
    </CollapsibleTrigger>
    <CollapsibleContent class="border-t border-border px-2 py-2">
      <slot />
    </CollapsibleContent>
  </Collapsible>
</template>
