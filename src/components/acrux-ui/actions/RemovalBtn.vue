<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, ref } from "vue";
import { cn } from "cn";
import { Button } from "../../ui/button";
import { Icon } from "../base";
import { Trash } from "@lucide/vue";
import ConfirmPopover from "./ConfirmPopover.vue";
import type { Removal } from "@geektr.cloud/acrux-core";

defineOptions({ name: "RemovalBtn", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    label?: string;
    message: string;
    ctx: Removal<unknown>;
    triggerLabel?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    actionLayout?: "icons" | "buttons";
    errorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    label: undefined,
    triggerLabel: "删除",
    confirmLabel: "确认删除",
    cancelLabel: "取消",
    actionLayout: "icons",
    errorText: undefined,
    class: undefined,
  },
);

const emit = defineEmits<{ (e: "removed"): void }>();
const open = ref(false);
// 空字符串 label 不产生可见文本，仍需 aria-label 兜底。
const hasVisibleLabel = computed(() => Boolean(props.label));
</script>

<template>
  <ConfirmPopover
    v-model:open="open"
    :message="message"
    :ctx="ctx"
    :confirm-label="confirmLabel"
    :cancel-label="cancelLabel"
    :error-text="errorText"
    :action-layout="actionLayout"
    confirm-variant="destructive"
    @removed="emit('removed')"
  >
    <template #trigger>
      <Button
        type="button"
        variant="destructive"
        data-slot="removal-btn"
        :aria-label="hasVisibleLabel ? undefined : triggerLabel"
        :title="hasVisibleLabel ? undefined : triggerLabel"
        :class="cn('cursor-pointer', props.class)"
        v-bind="$attrs"
      >
        <Icon :icon="Trash" />
        <slot>{{ label }}</slot>
      </Button>
    </template>
  </ConfirmPopover>
</template>
