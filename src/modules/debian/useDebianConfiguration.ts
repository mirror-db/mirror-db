import { computedAsync } from "@vueuse/core";
import { computed, reactive, readonly, ref } from "vue";

import {
  createDebianFormState,
  formatDebianError,
} from "./options";
import { renderDebianConfiguration } from "./render";

interface DebianConfigurationResult {
  output: Awaited<ReturnType<typeof renderDebianConfiguration>> | null;
  errorMessage: string;
}

export function useDebianConfiguration(origin: string) {
  const form = reactive(createDebianFormState());
  const release = computed({
    get: () => form.release,
    set(version: string) {
      const defaults = createDebianFormState(version);
      form.release = defaults.release;
      form.suites = defaults.suites;
      form.components = defaults.components;
      form.customSuites = "";
      form.customComponents = "";
    },
  });

  const evaluating = ref(false);
  const result = computedAsync<DebianConfigurationResult>(
    async () => {
      try {
        return {
          output: await renderDebianConfiguration(form, origin),
          errorMessage: "",
        };
      } catch (error) {
        return { output: null, errorMessage: formatDebianError(error) };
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
