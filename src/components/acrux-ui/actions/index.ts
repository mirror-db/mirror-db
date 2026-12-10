import type { ReferenceElement } from "reka-ui";
import { computed, defineComponent, h, ref, watch } from "vue";
import _ConfirmPopover from "./ConfirmPopover.vue";
import type { AsyncStatus, BaseData, BaseId, Removal, UseRemoval } from "@geektr.cloud/acrux-core";

export type ConfirmAction = readonly [status: AsyncStatus, execute: () => Promise<void>] | Removal<unknown>;

export { useFormModel } from "./utils";
export type { FormModelComponent, FormModelEmits, FormModelLoader, FormModelProps, UseFormModelOptions } from "./utils";
export { default as FormShell } from "./FormShell.vue";
export { default as RemovalBtn } from "./RemovalBtn.vue";
export { default as ConfirmPopover } from "./ConfirmPopover.vue";
export { default as Stepper } from "./Stepper.vue";
export { createStepperState } from "./stepper";
export type { StepperItem, StepperSlotProps, StepperState } from "./stepper";

export interface ConfirmPopoverOptions<T extends BaseData> {
  message: string | ((src: T | undefined) => string);
  useRemoval: UseRemoval<T>;
  confirmLabel?: string;
  cancelLabel?: string;
  errorText?: string;
  onRemoved?: () => void;
}

export const useConfirmPopover = <T extends BaseData>(opts: ConfirmPopoverOptions<T>) => {
  const id = ref<BaseId | undefined>();
  const anchor = ref<ReferenceElement>();
  const isOpen = ref(false);

  const ConfirmPopover = defineComponent({
    setup() {
      const removal = opts.useRemoval(id);
      const message = computed(() =>
        typeof opts.message === "function" ? opts.message(removal[2][0].value) : opts.message,
      );

      return () =>
        h(_ConfirmPopover, {
          anchor: anchor.value,
          message: message.value,
          ctx: removal,
          confirmLabel: opts.confirmLabel,
          cancelLabel: opts.cancelLabel,
          errorText: opts.errorText,
          open: isOpen.value,
          "onUpdate:open": (v: boolean) => (isOpen.value = v),
          onRemoved: () => opts.onRemoved?.(),
        });
    },
  });

  watch(isOpen, (value) => {
    if (value) return;
    anchor.value = undefined;
    id.value = undefined;
  });

  const open = (event: Event, _id: BaseId) => {
    anchor.value = event.target as ReferenceElement;
    id.value = _id;
    isOpen.value = true;
  };

  const close = () => {
    isOpen.value = false;
  };

  return { open, close, ConfirmPopover };
};
