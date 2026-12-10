import type { Component, ComputedOptions, MethodOptions } from "vue";
import { defineComponent, h, nextTick, onUnmounted, ref, useId } from "vue";
import { useModal, VueFinalModal } from "vue-final-modal";
import { Card, CardContent } from "../../ui/card";
import { defineAsyncView } from "../display";

/** 表单组件必须接收的 id（undefined 表示新建）。 */
export interface FormModelProps {
  id: string | undefined;
}

/** 表单组件必须通过 close 事件交出关闭意图，模态不自行导航。 */
export type FormModelEmits = { close: [] };

export type FormModelComponent = Component<
  FormModelProps,
  Record<string, unknown>,
  Record<string, unknown>,
  ComputedOptions,
  MethodOptions,
  FormModelEmits
>;

/** 异步表单加载器；调用方用 `() => import("./XxxEditor.vue")` 避免静态引入。 */
export type FormModelLoader = () => Promise<{ default: FormModelComponent }>;

export interface UseFormModelOptions {
  /** 可见标题；同时作为模态的 aria-labelledby 目标。 */
  title?: string;
  /** 无可见标题时的可访问名称，默认“表单”。 */
  ariaLabel?: string;
  /** 异步表单加载中的可见状态文案。 */
  loadingText?: string;
  /** 异步表单加载失败的标题。 */
  errorText?: string;
  /** 重新执行异步表单 loader 的按钮文案。 */
  retryLabel?: string;
  /** 模态关闭后回调；调用方可在此刷新详情等数据。 */
  onClosed?: () => void;
}

export const useFormModel = (loader: FormModelLoader, options: UseFormModelOptions = {}) => {
  const id = ref<string>();
  const titleId = `acrux-form-title-${useId()}`;
  const AsyncForm = defineAsyncView(loader, {
    loadingText: options.loadingText ?? "表单加载中…",
    errorText: options.errorText ?? "表单加载失败",
    retryLabel: options.retryLabel ?? "重试",
  });

  const component = defineComponent({
    setup() {
      return () =>
        h(
          VueFinalModal,
          {
            class: "flex overflow-y-auto py-[10vh]",
            contentClass: "m-auto flex w-full max-w-md flex-col px-4",
            focusTrap: { returnFocusOnDeactivate: true },
            escToClose: true,
            zIndexFn: ({ index }) => 50 + index,
            "aria-labelledby": options.title ? titleId : undefined,
            "aria-label": options.title ? undefined : (options.ariaLabel ?? "表单"),
          },
          {
            default: () =>
              h(
                Card,
                { class: "w-full" },
                {
                  default: () =>
                    h(
                      CardContent,
                      { class: "flex flex-col gap-3" },
                      {
                        default: () => [
                          options.title
                            ? h("h2", { id: titleId, class: "text-sm font-semibold" }, options.title)
                            : null,
                          h(AsyncForm, { id: id.value, onClose: handleClose }),
                        ],
                      },
                    ),
                },
              ),
          },
        );
    },
  });

  const { open, close, destroy } = useModal({ component });

  const handleClose = () => {
    void close().then(() => options.onClosed?.());
  };

  onUnmounted(destroy);

  const create = () => {
    close();
    nextTick(() => {
      id.value = undefined;
      open();
    });
  };

  const update = (_id: string) => {
    close();
    nextTick(() => {
      id.value = _id;
      open();
    });
  };

  return { create, update };
};
