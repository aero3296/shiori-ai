export type Status =
  | "pending"
  | "waiting_content"
  | "running"
  | "completed"
  | "failed"
  | "cancelled";

export interface AnalysisProgress {
  mode?: "single" | "chunked" | "offline" | "demo" | string;
  stage?:
    | "queued"
    | "chunking"
    | "extracting"
    | "reducing"
    | "completed"
    | "failed"
    | "cancelled"
    | string;
  body_runes?: number;
  total_chunks?: number;
  completed_chunks?: number;
  failed_chunks?: number;
  reduce_levels?: number;
  calls_used?: number;
  estimated_calls?: number;
  partial?: boolean;
  over_limit?: boolean;
  message?: string;
}

export interface Item {
  id: number;
  title: string;
  url: string;
  summary: string;
  tags: string[];
  category: string;
  key_points: string[];
  meta?: AnalysisProgress;
  progress?: AnalysisProgress;
  status: Status;
  error: string;
}
export const labels: Record<Status, string> = {
  pending: "待分析",
  waiting_content: "等待正文",
  running: "分析中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
};
