import { computedAsync } from "@vueuse/core";
import { computed, reactive, readonly, ref } from "vue";

import { createAptFormState, formatAptError } from "./options";
import { renderAptConfiguration } from "./render";
import type { AptGuideDefinition } from "./types";

interface AptConfigurationResult {
  output: Awaited<ReturnType<typeof renderAptConfiguration>> | null;
  errorMessage: string;
}

export function useAptConfiguration(definition: AptGuideDefinition, origin: string) {
  const form = reactive(createAptFormState(definition));
  const release = computed({
    get: () => form.release,
    set(version: string) {
      const defaults = createAptFormState(definition, version);
      form.release = defaults.release;
      form.suites = defaults.suites;
      form.components = defaults.components;
      form.customSuites = "";
      form.customComponents = "";
    },
  });

  const evaluating = ref(false);
  const result = computedAsync<AptConfigurationResult>(
    async () => {
      try {
        return {
          output: await renderAptConfiguration(definition, form, origin),
          errorMessage: "",
        };
      } catch (error) {
        return { output: null, errorMessage: formatAptError(error, definition) };
      }
    },
    { output: null, errorMessage: "" },
    { evaluating },
  );

  return {
    form,
    release,
    output: computed(() => result.value.output),
    errorMessage: computed(() => result.value.errorMessage),
    evaluating: readonly(evaluating),
  };
}
