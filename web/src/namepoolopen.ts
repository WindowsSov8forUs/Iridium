import { api, queryClient } from "./api/client";

export const namePoolQ = {
  queryKey: ["namepool"] as const,
  queryFn: () => api.namePool(),
  staleTime: 15_000,
};

export const namePoolAhead = () => void queryClient.prefetchQuery(namePoolQ);
