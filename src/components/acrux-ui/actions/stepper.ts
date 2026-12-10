export interface StepperItem {
  id: string;
  title: string;
  summary?: string;
  disabled?: boolean;
}

export interface StepperState {
  /** 当前唯一展开的步骤。 */
  current: string;
  /** 当前有效输入下最远已解锁的步骤。 */
  furthest: string;
}

export type StepperStatus = "current" | "completed" | "available" | "upcoming";

export interface StepperSlotProps {
  item: StepperItem;
  continue: () => void;
}

const stepIndex = (items: StepperItem[], id: string) => items.findIndex((item) => item.id === id);

/** 输入失效时由调用方重建状态，避免保留旧输入解锁的步骤。 */
export const createStepperState = (initialStep: string): StepperState => ({
  current: initialStep,
  furthest: initialStep,
});

export const canOpenStepperStep = (state: StepperState, step: string, items: StepperItem[]): boolean => {
  const targetIndex = stepIndex(items, step);
  const furthestIndex = stepIndex(items, state.furthest);
  const target = items[targetIndex];
  return Boolean(target && !target.disabled && furthestIndex >= 0 && targetIndex <= furthestIndex);
};

/** 只有已解锁且未禁用的步骤可以打开；当前步骤不重复更新。 */
export const openStepperStep = (state: StepperState, step: string, items: StepperItem[]): StepperState => {
  if (step === state.current) return state;
  if (!canOpenStepperStep(state, step, items)) return state;
  return { ...state, current: step };
};

/** 进入紧邻的下一步，不回退已经到达的最远步骤。 */
export const continueStepperStep = (state: StepperState, items: StepperItem[]): StepperState => {
  const currentIndex = stepIndex(items, state.current);
  const furthestIndex = stepIndex(items, state.furthest);
  const current = items[currentIndex];
  const next = items[currentIndex + 1];
  if (furthestIndex < 0 || !current || current.disabled || !next || next.disabled) return state;

  const nextIndex = currentIndex + 1;
  return {
    current: next.id,
    furthest: nextIndex > furthestIndex ? next.id : state.furthest,
  };
};

export const getStepperStatus = (state: StepperState, item: StepperItem, items: StepperItem[]): StepperStatus => {
  if (state.current === item.id) return "current";
  const itemIndex = stepIndex(items, item.id);
  const furthestIndex = stepIndex(items, state.furthest);
  if (itemIndex >= 0 && furthestIndex >= 0 && itemIndex < furthestIndex) return "completed";
  return canOpenStepperStep(state, item.id, items) ? "available" : "upcoming";
};
