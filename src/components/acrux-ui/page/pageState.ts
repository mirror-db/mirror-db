import type { ComponentInternalInstance } from "vue";

export const resolvePageErrorMessage = (error: unknown) => {
  if (error == null) return "";
  if (error instanceof Error) return error.message;
  if (typeof error === "string") return error;
  if (typeof error === "object" && "message" in error && typeof error.message === "string") {
    return error.message;
  }
  return String(error);
};

// Declared emits are filtered out of useAttrs(), so read the raw vnode props.
export const hasPageListener = (instance: ComponentInternalInstance | null, name: "create" | "retry") => {
  const suffix = `${name.charAt(0).toUpperCase()}${name.slice(1)}`;
  const listener = instance?.vnode.props?.[`on${suffix}`];
  return Array.isArray(listener) ? listener.length > 0 : typeof listener === "function";
};
