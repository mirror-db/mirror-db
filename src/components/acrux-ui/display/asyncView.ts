import type { Component } from "vue";
import { defineAsyncComponent, defineComponent, h } from "vue";
import { createAsyncLoaderRetry, Text } from "../base";
import { Spinner } from "../../ui/spinner";
import AsyncError from "./AsyncError.vue";

export interface AsyncViewOptions {
  loadingText?: string;
  errorText?: string;
  retryLabel?: string;
}

export type AsyncViewLoader<T extends Component> = () => Promise<{ default: T }>;

/** 为动态视图提供一致的加载状态、局部错误和仅重跑 loader 的重试。 */
export const defineAsyncView = <T extends Component>(loader: AsyncViewLoader<T>, options: AsyncViewOptions = {}): T => {
  const asyncRetry = createAsyncLoaderRetry();
  const component = defineAsyncComponent({
    loader: async () => (await loader()).default,
    delay: 0,
    loadingComponent: defineComponent({
      name: "AsyncViewLoading",
      inheritAttrs: false,
      setup() {
        return () =>
          h("div", { class: "flex items-center gap-2 py-4", role: "status" }, [
            h(Spinner, { "aria-hidden": "true" }),
            h(Text, { variant: "muted" }, { default: () => options.loadingText ?? "加载中…" }),
          ]);
      },
    }),
    errorComponent: defineComponent({
      name: "AsyncViewError",
      inheritAttrs: false,
      props: { error: { type: null, required: true } },
      setup(props) {
        return () =>
          h(AsyncError, {
            error: props.error,
            title: options.errorText ?? "加载失败",
            retryLabel: options.retryLabel ?? "重试",
            onRetry: asyncRetry.retry,
          });
      },
    }),
    onError: asyncRetry.onError,
  });

  return asyncRetry.withRetryBoundary(component) as T;
};
