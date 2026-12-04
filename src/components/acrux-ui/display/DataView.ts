import type { HTMLAttributes } from "vue";
import { defineComponent, h } from "vue";
import { cn } from "cn";

export const DataView = defineComponent({
  name: "DataView",
  inheritAttrs: false,
  setup(_, { slots, attrs }) {
    return () => {
      const { class: className, ...rest } = attrs;
      return h(
        "dl",
        {
          ...rest,
          "data-slot": "data-view",
          class: cn("divide-border divide-y text-xs", className as HTMLAttributes["class"]),
        },
        slots.default?.(),
      );
    };
  },
});

export const DataItem = defineComponent({
  name: "DataItem",
  inheritAttrs: false,
  props: {
    label: { type: String, default: "" },
  },
  setup(props, { slots, attrs }) {
    return () => {
      const { class: className, ...rest } = attrs;
      return h(
        "div",
        {
          ...rest,
          "data-slot": "data-item",
          class: cn("flex gap-2 py-2 leading-6", className as HTMLAttributes["class"]),
        },
        [
          h("dt", { class: "text-muted-foreground w-24 shrink-0 self-start" }, slots.label?.() ?? props.label),
          h("dd", { class: "text-foreground flex min-w-0 flex-1 items-center gap-2" }, slots.default?.()),
        ],
      );
    };
  },
});
