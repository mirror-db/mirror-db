<script setup lang="ts">
import { onMounted, ref, useId } from "vue";
import { VueFinalModal } from "vue-final-modal";
import QRCode from "qrcode";
import { X } from "@lucide/vue";
import { Card, CardContent, CardHeader } from "../../ui/card";
import { IconBtn, Text } from "../base";

defineOptions({ name: "QrModal" });

const props = withDefaults(
  defineProps<{
    value: string;
    onClose?: () => void;
    title?: string;
    closeLabel?: string;
    loadingText?: string;
    errorText?: string;
  }>(),
  {
    onClose: undefined,
    title: "二维码",
    closeLabel: "关闭二维码",
    loadingText: "生成中…",
    errorText: "二维码生成失败",
  },
);

const titleId = useId();
const closeButton = ref<InstanceType<typeof IconBtn> | null>(null);
const dataUrl = ref("");
const error = ref("");

const initialFocus = (): HTMLElement | false => {
  const element = closeButton.value?.$el as HTMLElement | undefined;
  return element ?? false;
};

onMounted(async () => {
  try {
    dataUrl.value = await QRCode.toDataURL(props.value, {
      errorCorrectionLevel: "M",
      margin: 2,
      width: 256,
    });
  } catch (err) {
    error.value = err instanceof Error && err.message ? `${props.errorText}：${err.message}` : props.errorText;
  }
});
</script>

<template>
  <VueFinalModal
    class="flex items-center justify-center"
    :aria-labelledby="titleId"
    :focus-trap="{ initialFocus }"
    @click-outside="onClose?.()"
  >
    <Card class="max-w-xs">
      <CardHeader class="flex flex-row items-center justify-between gap-2">
        <Text :id="titleId" variant="section">{{ title }}</Text>
        <IconBtn ref="closeButton" :icon="X" :aria-label="closeLabel" @click="onClose?.()" />
      </CardHeader>
      <CardContent class="flex flex-col items-center gap-2">
        <Text v-if="error" role="alert" class="text-destructive">{{ error }}</Text>
        <Text v-else-if="!dataUrl" variant="muted" role="status">
          {{ loadingText }}
        </Text>
        <div v-else class="bg-white p-2">
          <img :src="dataUrl" :alt="`${title}：${value}`" width="256" height="256" class="block size-64" />
        </div>
        <Text variant="muted" class="max-w-64 font-mono break-all">{{ value }}</Text>
      </CardContent>
    </Card>
  </VueFinalModal>
</template>
