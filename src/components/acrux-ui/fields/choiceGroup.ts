import type { InjectionKey } from "vue";

export interface ChoiceGroupContext {
  readonly multiple: boolean;
  readonly name: string;
  readonly disabled: boolean;
  isSelected(value: string): boolean;
  update(value: string, checked: boolean): void;
}

export const ChoiceGroupKey: InjectionKey<ChoiceGroupContext> = Symbol("ChoiceGroup");
