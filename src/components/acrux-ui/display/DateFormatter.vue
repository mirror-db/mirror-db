<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import type { Locale } from "date-fns";
import { computed } from "vue";
import { format as formatDate, formatDistanceToNow } from "date-fns";
import { zhCN } from "date-fns/locale/zh-CN";
import { cn } from "cn";
import { EmptyValue } from "../base";
import { Separator } from "../../ui/separator";

defineOptions({ name: "DateFormatter", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: Date | string | number;
    format?: string;
    additionDistance?: boolean;
    locale?: Locale;
    class?: HTMLAttributes["class"];
  }>(),
  {
    format: "datetime",
    additionDistance: false,
    locale: () => zhCN,
    class: undefined,
  },
);

const dateFormatPresets: Record<string, string> = {
  date: "yyyy-MM-dd",
  datetime: "yyyy-MM-dd HH:mm:ss",
  time: "HH:mm:ss",
  timestamp: "T",
};

const date = computed(() => (props.value instanceof Date ? props.value : new Date(props.value)));
const invalid = computed(() => Number.isNaN(date.value.getTime()));

const distance = computed(() =>
  invalid.value ? "" : formatDistanceToNow(date.value, { addSuffix: true, locale: props.locale }),
);

const dateString = computed(() => {
  if (invalid.value) return "";
  if (props.format === "distance") return distance.value;
  return formatDate(date.value, dateFormatPresets[props.format] ?? props.format, { locale: props.locale });
});
</script>

<template>
  <span v-bind="$attrs" data-slot="date-formatter" :class="cn('inline-flex items-center gap-1', props.class)">
    <EmptyValue v-if="invalid" />
    <span v-else-if="format === 'distance'">{{ distance }}</span>
    <template v-else>
      <span>{{ dateString }}</span>
      <template v-if="additionDistance">
        <Separator as="span" orientation="vertical" data-slot="v-separator" class="mx-1" />
        <span class="text-muted-foreground">{{ distance }}</span>
      </template>
    </template>
  </span>
</template>
