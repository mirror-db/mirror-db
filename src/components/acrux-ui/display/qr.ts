/** 异步 modal 没有成功挂载时，先结束打开流程，再把错误交给触发器旁 UI。 */
export const failModalLoad = (
  error: Error,
  fail: () => void,
  destroy: () => void,
  onError: (error: unknown) => void,
) => {
  onError(error);
  fail();
  destroy();
};

/** modal.open 拒绝没有 modal 内渲染位置，把错误交给触发器旁的局部 UI。 */
export const captureModalOpenError = async (open: () => Promise<unknown>, onError: (error: unknown) => void) => {
  try {
    await open();
  } catch (error) {
    onError(error);
  }
};
