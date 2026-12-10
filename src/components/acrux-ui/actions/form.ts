import type { AsyncStatus } from "@geektr.cloud/acrux-core";

export type ValidateForm = () => boolean | Promise<boolean>;
export type SubmitForm = () => unknown | Promise<unknown>;

export type FormSubmissionResult = { type: "success" } | { type: "invalid" } | { type: "error"; error: unknown };

/** 本地 pending 覆盖校验阶段，外部 loading 覆盖实际提交阶段。 */
export const canSubmitForm = (pending: boolean, loading: boolean) => !pending && !loading;

/** novalidate 表单校验失败后，把焦点送到首个无效字段，确保错误可被读屏器感知。 */
export const focusFirstInvalidField = (form: HTMLFormElement | undefined) => {
  const invalidField = form?.querySelector<HTMLElement>('[data-invalid="true"]');
  const control =
    invalidField?.querySelector<HTMLElement>(
      '[aria-invalid="true"], input, select, textarea, button, [tabindex]:not([tabindex="-1"])',
    ) ?? form?.querySelector<HTMLElement>('[aria-invalid="true"]');
  control?.focus();
};

/** 只有校验通过、提交完成且 status.error 为空时才允许关闭。 */
export const runFormSubmission = async (
  status: Pick<AsyncStatus, "error">,
  validate: ValidateForm | undefined,
  submit: SubmitForm,
): Promise<FormSubmissionResult> => {
  try {
    if (validate && !(await validate())) return { type: "invalid" };
    await submit();
    // useAsyncState 会吞掉异常并写入 status.error；抛出异常则由这里转为失败结果。
    if (status.error) return { type: "error", error: status.error };
    return { type: "success" };
  } catch (error) {
    return { type: "error", error };
  }
};
