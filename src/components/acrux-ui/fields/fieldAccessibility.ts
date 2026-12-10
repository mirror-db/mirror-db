import { computed, toValue, useAttrs, useId, type MaybeRefOrGetter } from "vue";

const controlAriaAttrs = ["aria-label", "aria-labelledby", "aria-invalid"] as const;

export const useFieldAccessibility = (
  hasError: MaybeRefOrGetter<unknown>,
  errorIdSource?: MaybeRefOrGetter<string>,
) => {
  const attrs = useAttrs();
  const generatedErrorId = `${useId()}-error`;
  const errorId = computed(() => (errorIdSource ? toValue(errorIdSource) : generatedErrorId));

  const controlAttrs = computed(() => {
    const picked: Record<string, unknown> = {};
    for (const name of controlAriaAttrs) {
      if (attrs[name] !== undefined) picked[name] = attrs[name];
    }
    return picked;
  });

  const rootAttrs = computed(() => {
    const rest: Record<string, unknown> = {};
    for (const [name, value] of Object.entries(attrs)) {
      if (name === "aria-describedby" || (controlAriaAttrs as readonly string[]).includes(name)) continue;
      rest[name] = value;
    }
    return rest;
  });

  const describedBy = computed(() => {
    const ids = [attrs["aria-describedby"], toValue(hasError) ? errorId.value : undefined].filter(
      (id): id is string => typeof id === "string" && id.length > 0,
    );
    return ids.length > 0 ? ids.join(" ") : undefined;
  });

  return { controlAttrs, rootAttrs, errorId, describedBy };
};
