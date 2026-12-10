<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { computed, nextTick, ref, shallowRef, useId } from "vue";
import type { AsyncStatus } from "@geektr.cloud/acrux-core";
import { cn } from "cn";
import { Button } from "../../ui/button";
import { FieldGroup, FieldLegend, FieldSet } from "../../ui/field";
import { Notice } from "../display";
import { canSubmitForm, focusFirstInvalidField, runFormSubmission } from "./form";
import type { SubmitForm, ValidateForm } from "./form";

defineOptions({ name: "FormShell", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    title: string;
    status: AsyncStatus;
    validate?: ValidateForm;
    submit: SubmitForm;
    saveLabel?: string;
    savingLabel?: string;
    cancelLabel?: string;
    errorTitle?: string;
    unknownErrorText?: string;
    class?: HTMLAttributes["class"];
  }>(),
  {
    validate: undefined,
    saveLabel: "保存",
    savingLabel: "保存中…",
    cancelLabel: "取消",
    errorTitle: "保存失败",
    unknownErrorText: "未知错误",
    class: undefined,
  },
);

const emit = defineEmits<{ close: [] }>();
const titleId = `${useId()}-form-title`;
const formElement = ref<HTMLFormElement>();
const pending = ref(false);
const noCommandError = Symbol("no-command-error");
const commandError = shallowRef<unknown>(noCommandError);
const busy = computed(() => pending.value || props.status.loading);
const hasError = computed(() => commandError.value !== noCommandError || Boolean(props.status.error));
const currentError = computed(() => (commandError.value === noCommandError ? props.status.error : commandError.value));
const errorMessage = computed(() =>
  currentError.value instanceof Error ? currentError.value.message : props.unknownErrorText,
);

const onSubmit = async () => {
  if (!canSubmitForm(pending.value, props.status.loading)) return;
  pending.value = true;
  commandError.value = noCommandError;
  try {
    const result = await runFormSubmission(props.status, props.validate, props.submit);
    if (result.type === "invalid") {
      await nextTick();
      focusFirstInvalidField(formElement.value);
    }
    if (result.type === "error") commandError.value = result.error;
    if (result.type === "success") emit("close");
  } finally {
    pending.value = false;
  }
};
</script>

<template>
  <form
    ref="formElement"
    v-bind="$attrs"
    data-slot="form-shell"
    novalidate
    :aria-labelledby="titleId"
    :aria-busy="busy"
    :class="cn('w-full max-w-md', props.class)"
    @submit.prevent="void onSubmit()"
  >
    <FieldSet>
      <FieldLegend :id="titleId">{{ title }}</FieldLegend>
      <FieldGroup>
        <slot />
      </FieldGroup>
    </FieldSet>
    <Notice v-if="hasError" tone="error" :title="errorTitle" class="mt-4">
      {{ errorMessage }}
    </Notice>
    <div data-slot="form-shell-actions" class="mt-4 flex justify-end gap-2">
      <Button type="submit" :disabled="busy">{{ busy ? savingLabel : saveLabel }}</Button>
      <Button type="button" variant="secondary" :disabled="busy" @click="emit('close')">
        {{ cancelLabel }}
      </Button>
    </div>
  </form>
</template>
