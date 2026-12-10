import type { Component } from "vue";
import { defineComponent, h, ref } from "vue";

/** 为 defineAsyncComponent 提供可见错误所需的重试边界。 */
export const createAsyncLoaderRetry = () => {
  const boundaryKey = ref(0);
  let retryLoader: (() => void) | undefined;

  const retry = () => {
    const load = retryLoader;
    if (!load) return;
    // 防止在边界更新前重复点击；只重跑 loader，不刷新宿主页面。
    retryLoader = undefined;
    load();
    boundaryKey.value += 1;
  };

  const onError = (_error: Error, load: () => void, fail: () => void) => {
    retryLoader = load;
    // Vue 3.5 的 errorComponent 只接收 error；fail 后由共享错误 UI 调用 retry。
    fail();
  };

  const withRetryBoundary = <T extends Component>(component: T): T =>
    // attrs 与 slots 原样透传，因此保留原组件的调用方类型。
    defineComponent({
      name: "AsyncLoaderRetryBoundary",
      inheritAttrs: false,
      setup(_, { attrs, slots }) {
        return () => h(component, { ...attrs, key: boundaryKey.value }, slots);
      },
    }) as T;

  return { retry, onError, withRetryBoundary };
};
