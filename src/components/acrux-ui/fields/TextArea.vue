<script setup lang="ts" generic="T = string">
import { computed, ref, useAttrs, useId, watch, type HTMLAttributes } from "vue";
import { Textarea } from "../../ui/textarea";
import { cn } from "cn";
import FieldError from "./FieldError.vue";
import { useFieldAccessibility } from "./fieldAccessibility";
import type { TextAreaCodec } from "./textArea";

defineOptions({ name: "TextArea", inheritAttrs: false });

const props = withDefaults(
  defineProps<{
    codec?: "json" | TextAreaCodec<T>;
    disabled?: boolean;
    class?: HTMLAttributes["class"];
    id?: string;
    invalidText?: string;
  }>(),
  {
    codec: undefined,
    disabled: false,
    class: undefined,
    id: undefined,
    invalidText: undefined,
  },
);

const model = defineModel<T>({ required: true });
const emit = defineEmits<{ "update:invalid": [invalid: boolean] }>();

// Native attrs and listeners belong to the textarea; class only affects the wrapper.
const attrs = useAttrs();
const generatedId = useId();
const fieldId = computed(() => props.id ?? `${generatedId}-text`);
const invalid = ref(false);
const { errorId, describedBy } = useFieldAccessibility(
  () => invalid.value,
  () => `${fieldId.value}-error`,
);

type AriaInvalid = boolean | "true" | "false" | "grammar" | "spelling";

const externalInvalid = computed<AriaInvalid | undefined>(() => {
  const value = attrs["aria-invalid"];
  if (
    value === true ||
    value === false ||
    value === "true" ||
    value === "false" ||
    value === "grammar" ||
    value === "spelling"
  ) {
    return value;
  }
  return undefined;
});

const invalidState = computed<AriaInvalid | undefined>(() => (invalid.value ? true : externalInvalid.value));
const resolvedInvalidText = computed(
  () => props.invalidText ?? (props.codec === "json" ? "JSON 格式无效" : "文本格式无效"),
);
const spellcheck = computed(() => (props.codec ? "false" : attrs.spellcheck));

const jsonCodec: TextAreaCodec<unknown> = {
  format: (value) => JSON.stringify(value ?? null, null, 2) ?? "null",
  parse: (text) => JSON.parse(text) as unknown,
};
const plainTextCodec: TextAreaCodec<string> = {
  format: (value) => value,
  parse: (text) => text,
};
const resolvedCodec = computed<TextAreaCodec<T>>(() => {
  if (props.codec === "json") return jsonCodec as TextAreaCodec<T>;
  return props.codec ?? (plainTextCodec as unknown as TextAreaCodec<T>);
});
const text = ref(resolvedCodec.value.format(model.value));

const setInvalid = (value: boolean) => {
  invalid.value = value;
  emit("update:invalid", value);
};

watch([model, resolvedCodec], ([value]) => {
  // Preserve the draft for our own writes and equivalent parent clones.
  try {
    if (resolvedCodec.value.format(resolvedCodec.value.parse(text.value)) === resolvedCodec.value.format(value)) return;
  } catch {
    // An invalid draft always yields to a real external model update.
  }
  text.value = resolvedCodec.value.format(value);
  setInvalid(false);
});

const onInput = (event: Event) => {
  const raw = (event.target as HTMLTextAreaElement).value;
  text.value = raw;
  try {
    model.value = resolvedCodec.value.parse(raw);
    setInvalid(false);
  } catch {
    // Keep the last valid value upstream; only flag the local draft as unparseable.
    setInvalid(true);
  }
};
</script>

<template>
  <div data-slot="text-area" :class="cn('flex min-w-0 flex-col gap-1', props.class)">
    <Textarea
      :id="fieldId"
      v-bind="attrs"
      :model-value="text"
      :disabled="disabled"
      :aria-invalid="invalidState"
      :aria-describedby="describedBy"
      :class="props.codec ? 'font-mono text-xs' : 'text-xs'"
      :spellcheck="spellcheck"
      @input="onInput"
    />
    <FieldError v-if="invalid" :id="errorId" data-slot="text-area-error">
      <slot name="error">{{ resolvedInvalidText }}</slot>
    </FieldError>
  </div>
</template>
