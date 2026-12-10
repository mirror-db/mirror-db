<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, ref, watch } from "vue";
import { cn } from "cn";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "../../ui/popover";
import { Button } from "../../ui/button";
import { Spinner } from "../../ui/spinner";
import { Icon, IconBtn, Text } from "../base";
import type { ReferenceElement } from "reka-ui";
import { Check, Trash2, X } from "@lucide/vue";
import type { ConfirmAction } from "./index";

defineOptions({ inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    anchor?: ReferenceElement;
    message: string;
    ctx: ConfirmAction;
    confirmLabel?: string;
    cancelLabel?: string;
    errorText?: string;
    confirmVariant?: "secondary" | "destructive";
    actionLayout?: "icons" | "buttons";
    class?: HTMLAttributes["class"];
  }>(),
  {
    anchor: undefined,
    confirmLabel: "确认删除",
    cancelLabel: "取消",
    errorText: undefined,
    confirmVariant: "secondary",
    actionLayout: "icons",
    class: undefined,
  },
);

const emit = defineEmits<{ (e: "removed"): void }>();
const open = defineModel<boolean>("open", { default: false });
const attempted = ref(false);

// 直接读取 props.ctx，避免 setup 时解构后 id / removal 变化仍持旧引用。
const status = computed(() => props.ctx[0]);

watch([open, () => status.value.loading], ([isOpen, loading]) => {
  // 删除进行中可能因外部原因触发关闭；此时保留 attempted，避免错误提示被提前清掉。
  if (!isOpen && !loading) attempted.value = false;
});

const errorMessage = computed(() => {
  if (!attempted.value) return "";
  const error = status.value.error;
  if (!error) return "";
  return props.errorText ?? (error instanceof Error ? error.message : String(error));
});

// 进行中不允许 Esc、外部点击或 light dismiss 关掉确认层。
const guardDismiss = (event: Event) => {
  if (status.value.loading) event.preventDefault();
};

// trigger 再次点击也走受控开关；删除进行中直接拒绝关闭。
const setOpen = (value: boolean) => {
  if (!value && props.ctx[0].loading) return;
  open.value = value;
};

const submit = async () => {
  if (status.value.loading) return;
  attempted.value = true;
  await props.ctx[1]();
  // useAsyncState 会吞掉异常并写入 status.error；仅无错误时视为删除成功。
  if (status.value.error) return;
  open.value = false;
  emit("removed");
};
</script>

<template>
  <Popover :open="open" @update:open="setOpen">
    <PopoverAnchor v-if="anchor" :reference="anchor" />
    <PopoverTrigger v-else-if="$slots.trigger" as-child>
      <slot name="trigger" />
    </PopoverTrigger>
    <PopoverContent
      v-bind="$attrs"
      data-slot="confirm-popover"
      side="left"
      :class="cn('w-auto', props.class)"
      @escape-key-down="guardDismiss"
      @interact-outside="guardDismiss"
    >
      <div class="flex flex-row flex-wrap items-center gap-2" data-slot="confirm-popover-actions">
        <div>{{ message }}</div>
        <template v-if="actionLayout === 'buttons'">
          <Button type="button" size="sm" :variant="confirmVariant" :disabled="status.loading" @click="void submit()">
            <Spinner v-if="status.loading" />
            {{ confirmLabel }}
          </Button>
          <Button type="button" size="sm" variant="outline" :disabled="status.loading" @click="setOpen(false)">
            {{ cancelLabel }}
          </Button>
        </template>
        <template v-else>
          <IconBtn
            type="button"
            :variant="confirmVariant"
            :aria-label="confirmLabel"
            :disabled="status.loading"
            @click="void submit()"
          >
            <Spinner v-if="status.loading" />
            <Icon v-else :icon="confirmVariant === 'destructive' ? Trash2 : Check" />
          </IconBtn>
          <IconBtn type="button" :aria-label="cancelLabel" :disabled="status.loading" @click="setOpen(false)">
            <Icon :icon="X" />
          </IconBtn>
        </template>
      </div>
      <Text v-if="errorMessage" class="text-destructive" role="alert">{{ errorMessage }}</Text>
    </PopoverContent>
  </Popover>
</template>
