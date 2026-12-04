import { useFetch } from "@vueuse/core";
import { computed, reactive } from "vue";

import type { MdbEndpointCatalog } from "@/config/endpoint-catalog";

import {
  createDockerFormState,
  createDockerInstallScript,
} from "./script";

interface DockerScriptResult {
  script: string;
  errorMessage: string;
}

export function useDockerScript(endpoints: MdbEndpointCatalog) {
  const form = reactive(createDockerFormState());
  const {
    data: inlineKey,
    error: keyError,
    isFetching,
  } = useFetch(`${endpoints.keys}/apt/docker-ce/in-sources`).text();

  const result = computed<DockerScriptResult>(() => {
    if (keyError.value) {
      return {
        script: "",
        errorMessage: "无法获取 Docker 签名证书，请稍后重试。",
      };
    }
    const key = inlineKey.value;
    if (!key) return { script: "", errorMessage: "" };

    try {
      return {
        script: createDockerInstallScript(form, endpoints, key),
        errorMessage: "",
      };
    } catch (error) {
      return {
        script: "",
        errorMessage: error instanceof Error && error.message === "packages must not be empty"
          ? "至少选择一个 Docker 软件包。"
          : "生成安装脚本时发生错误，请检查选项后重试。",
      };
    }
  });

  return {
    form,
    script: computed(() => result.value.script),
    errorMessage: computed(() => result.value.errorMessage),
    evaluating: isFetching,
  };
}
