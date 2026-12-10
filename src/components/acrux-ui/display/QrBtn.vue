<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { defineAsyncComponent, defineComponent, onBeforeUnmount, ref } from "vue";
import { useModal } from "vue-final-modal";
import { QrCode } from "@lucide/vue";
import { cn } from "cn";
import { IconBtn, Text } from "../base";
import AsyncError from "./AsyncError.vue";
import { captureModalOpenError, failModalLoad } from "./qr";

defineOptions({ name: "QrBtn", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    value: string;
    small?: boolean;
    label?: string;
    modalTitle?: string;
    closeLabel?: string;
    loadingText?: string;
    errorText?: string;
    retryLabel?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    small: false,
    label: "查看二维码",
    modalTitle: "二维码",
    closeLabel: "关闭二维码",
    loadingText: "生成中…",
    errorText: "二维码生成失败",
    retryLabel: "重试",
    class: undefined,
  },
);

const opening = ref(false);
const openError = ref<unknown>(null);

// 懒加载分块：二维码编码器与模态标记不进入主 bundle。
const QrModal = defineAsyncComponent({
  loader: () => import("./QrModal.vue"),
  // 错误呈现在触发器旁，而不是脱离 VueFinalModal 的加载占位中。
  errorComponent: defineComponent({ name: "QrModalLoadError", setup: () => () => null }),
  onError: (error, _retry, fail) => {
    failModalLoad(
      error,
      fail,
      () => modal.destroy(),
      (cause) => {
        openError.value = cause;
      },
    );
  },
});

// 在 setup 注册，卸载时才能连同仍打开的模态一起 destroy，避免路由切换后残留。
const modalValue = ref("");
const modal = useModal({
  component: QrModal,
  attrs: () => ({
    value: modalValue.value,
    title: props.modalTitle,
    closeLabel: props.closeLabel,
    loadingText: props.loadingText,
    errorText: props.errorText,
    onClose: () => {
      void modal.close();
    },
  }),
});

const open = async () => {
  if (!props.value || opening.value) return;
  // 每次打开都写入当前值；关闭后模态卸载，重新打开会重新生成二维码。
  modalValue.value = props.value;
  openError.value = null;
  opening.value = true;
  try {
    await captureModalOpenError(modal.open, (error) => {
      openError.value = error;
    });
  } finally {
    opening.value = false;
  }
};

onBeforeUnmount(() => {
  modal.destroy();
});
</script>

<template>
  <div data-slot="qr-btn" class="inline-flex min-w-0 max-w-full flex-col items-start gap-2 align-top">
    <IconBtn
      v-bind="$attrs"
      :icon="QrCode"
      :size="small ? 'icon-xs' : 'icon'"
      :aria-label="label"
      :aria-busy="opening ? 'true' : undefined"
      :disabled="!value || opening"
      :class="cn('shrink-0', props.class)"
      @click="open"
    />
    <Text v-if="opening && openError === null" variant="muted" role="status" class="max-w-md">
      {{ loadingText }}
    </Text>
    <AsyncError
      v-if="openError !== null"
      :error="openError"
      :title="errorText"
      :retry-label="retryLabel"
      class="max-w-md"
      @retry="open"
    />
  </div>
</template>
