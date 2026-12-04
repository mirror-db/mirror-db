import { createMdbEndpoints } from "./endpoint-catalog";

export const MdbServer = location.hostname;
export const MdbEndpoints = createMdbEndpoints(location);

export { createMdbEndpoints } from "./endpoint-catalog";
