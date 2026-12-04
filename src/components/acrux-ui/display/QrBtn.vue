<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { defineAsyncComponent, onBeforeUnmount, ref } from "vue";
import { useModal } from "vue-final-modal";
import { QrCode } from "@lucide/vue";
import { cn } from "cn";
import { IconBtn } from "../base";

defineOptions({ name: "QrBtn" });

const props = withDefaults(
  defineProps<{
    value: string;
    small?: boolean;
    label?: string;
    modalTitle?: string;
    closeLabel?: string;
    loadingText?: string;
    errorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    small: false,
    label: "查看二维码",
    modalTitle: "二维码",
    closeLabel: "关闭二维码",
    loadingText: "生成中…",
    errorText: "二维码生成失败",
    class: undefined,
  },
);

// 懒加载分块：二维码编码器与模态标记不进入主 bundle。
const QrModal = defineAsyncComponent(() => import("./QrModal.vue"));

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

const open = () => {
  if (!props.value) return;
  // 每次打开都写入当前值；关闭后模态卸载，重新打开会重新生成二维码。
  modalValue.value = props.value;
  void modal.open();
};

onBeforeUnmount(() => {
  modal.destroy();
});
</script>

<template>
  <IconBtn
    :icon="QrCode"
    :size="small ? 'icon-xs' : 'icon'"
    :aria-label="label"
    :disabled="!value"
    :class="cn('shrink-0', props.class)"
    @click="open"
  />
</template>
