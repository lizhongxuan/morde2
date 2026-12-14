-- +goose Up
CREATE TABLE openmausbot_routine_notification_scans (
  bot_id             text PRIMARY KEY REFERENCES openmausbot_bot_mappings(bot_id) ON DELETE CASCADE,
  owner_id           text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  next_scan_at       timestamptz NOT NULL DEFAULT clock_timestamp(),
  claim_owner        text,
  claim_version      bigint NOT NULL DEFAULT 0 CHECK (claim_version >= 0),
  claim_expires_at   timestamptz,
  CHECK ((claim_owner IS NULL AND claim_expires_at IS NULL) OR
    (claim_owner IS NOT NULL AND length(claim_owner) BETWEEN 1 AND 128 AND claim_expires_at IS NOT NULL))
);

CREATE INDEX openmausbot_routine_notification_scans_due
  ON openmausbot_routine_notification_scans(next_scan_at, bot_id);

ALTER TABLE notification_source_events
  DROP CONSTRAINT notification_source_events_source_kind_check,
  DROP CONSTRAINT notification_source_events_event_kind_check,
  DROP CONSTRAINT notification_source_events_check;

ALTER TABLE notification_source_events
  ADD CONSTRAINT notification_source_events_source_kind_check
    CHECK (source_kind IN ('goal', 'project_work_item', 'monitor', 'openmausbot_routine_run')),
  ADD CONSTRAINT notification_source_events_event_kind_check
    CHECK (event_kind IN (
      'goal_step_blocked', 'goal_completed', 'project_work_item_blocked', 'project_work_item_delivered',
      'monitor_satisfied', 'routine_run_completed', 'routine_run_failed'
    )),
  ADD CONSTRAINT notification_source_events_check CHECK (
    (source_kind = 'goal' AND project_id IS NULL AND event_kind IN ('goal_step_blocked', 'goal_completed')) OR
    (source_kind = 'project_work_item' AND project_id IS NOT NULL AND source_id ~ '^j[a-z0-9]{7}$' AND
      event_kind IN ('project_work_item_blocked', 'project_work_item_delivered')) OR
    (source_kind = 'monitor' AND project_id IS NULL AND source_id ~ '^n[a-z0-9]{7}$' AND event_kind = 'monitor_satisfied') OR
    (source_kind = 'openmausbot_routine_run' AND project_id IS NULL AND source_id ~ '^[A-Za-z0-9_-]{1,128}$' AND
      event_kind IN ('routine_run_completed', 'routine_run_failed'))
  );

CREATE UNIQUE INDEX notification_source_events_routine_run_recipient_unique
  ON notification_source_events(source_id, recipient_id)
  WHERE source_kind = 'openmausbot_routine_run';

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
  'completed', 'failed', 'approval_required', 'clarification_required', 'attention_required',
  'goal_step_blocked', 'goal_completed', 'project_work_item_blocked', 'project_work_item_delivered',
  'monitor_satisfied', 'routine_run_completed', 'routine_run_failed'
));

ALTER TABLE notifications DROP CONSTRAINT notifications_summary_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_summary_check CHECK (summary IN (
  '任务已完成', '任务执行失败', '任务等待审批', '任务等待补充信息', '任务需要你处理',
  '目标步骤遇到阻塞', '目标已完成', '项目工作项遇到阻塞', '项目工作项已交付', '条件监控已满足',
  'Bot 计划已完成', 'Bot 计划运行失败'
));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_summary_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_summary_check CHECK (
  (kind = 'completed' AND summary = '任务已完成') OR
  (kind = 'failed' AND summary = '任务执行失败') OR
  (kind = 'approval_required' AND summary = '任务等待审批') OR
  (kind = 'clarification_required' AND summary = '任务等待补充信息') OR
  (kind = 'attention_required' AND summary = '任务需要你处理') OR
  (kind = 'goal_step_blocked' AND summary = '目标步骤遇到阻塞') OR
  (kind = 'goal_completed' AND summary = '目标已完成') OR
  (kind = 'project_work_item_blocked' AND summary = '项目工作项遇到阻塞') OR
  (kind = 'project_work_item_delivered' AND summary = '项目工作项已交付') OR
  (kind = 'monitor_satisfied' AND summary = '条件监控已满足') OR
  (kind = 'routine_run_completed' AND summary = 'Bot 计划已完成') OR
  (kind = 'routine_run_failed' AND summary = 'Bot 计划运行失败')
);

ALTER TABLE notifications DROP CONSTRAINT notifications_source_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_source_kind_check
  CHECK (source_kind IS NULL OR source_kind IN ('goal', 'project_work_item', 'monitor', 'openmausbot_routine_run'));

ALTER TABLE notifications DROP CONSTRAINT notifications_source_identity_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_source_identity_check CHECK (
  (task_id IS NOT NULL AND event_sequence IS NOT NULL AND source_event_id IS NULL AND
    source_kind IS NULL AND source_id IS NULL AND source_version IS NULL AND project_id IS NULL) OR
  (task_id IS NULL AND event_sequence IS NULL AND source_event_id IS NOT NULL AND
    source_kind IS NOT NULL AND source_id IS NOT NULL AND source_version IS NOT NULL AND source_version > 0 AND
    ((source_kind = 'goal' AND project_id IS NULL) OR
     (source_kind = 'project_work_item' AND project_id IS NOT NULL) OR
     (source_kind IN ('monitor', 'openmausbot_routine_run') AND project_id IS NULL)))
);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM notification_source_events WHERE source_kind = 'openmausbot_routine_run')
     OR EXISTS (SELECT 1 FROM notifications WHERE source_kind = 'openmausbot_routine_run') THEN
    RAISE EXCEPTION 'cannot roll back OpenMausBot routine notification history';
  END IF;
END
$$;
-- +goose StatementEnd

DROP INDEX notification_source_events_routine_run_recipient_unique;
DROP TABLE openmausbot_routine_notification_scans;

ALTER TABLE notifications DROP CONSTRAINT notifications_source_identity_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_source_identity_check CHECK (
  (task_id IS NOT NULL AND event_sequence IS NOT NULL AND source_event_id IS NULL AND
    source_kind IS NULL AND source_id IS NULL AND source_version IS NULL AND project_id IS NULL) OR
  (task_id IS NULL AND event_sequence IS NULL AND source_event_id IS NOT NULL AND
    source_kind IS NOT NULL AND source_id IS NOT NULL AND source_version IS NOT NULL AND source_version > 0 AND
    ((source_kind = 'goal' AND project_id IS NULL) OR
     (source_kind = 'project_work_item' AND project_id IS NOT NULL) OR
     (source_kind = 'monitor' AND project_id IS NULL)))
);

ALTER TABLE notifications DROP CONSTRAINT notifications_source_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_source_kind_check
  CHECK (source_kind IS NULL OR source_kind IN ('goal', 'project_work_item', 'monitor'));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_summary_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_summary_check CHECK (
  (kind = 'completed' AND summary = '任务已完成') OR
  (kind = 'failed' AND summary = '任务执行失败') OR
  (kind = 'approval_required' AND summary = '任务等待审批') OR
  (kind = 'clarification_required' AND summary = '任务等待补充信息') OR
  (kind = 'attention_required' AND summary = '任务需要你处理') OR
  (kind = 'goal_step_blocked' AND summary = '目标步骤遇到阻塞') OR
  (kind = 'goal_completed' AND summary = '目标已完成') OR
  (kind = 'project_work_item_blocked' AND summary = '项目工作项遇到阻塞') OR
  (kind = 'project_work_item_delivered' AND summary = '项目工作项已交付') OR
  (kind = 'monitor_satisfied' AND summary = '条件监控已满足')
);

ALTER TABLE notifications DROP CONSTRAINT notifications_summary_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_summary_check CHECK (summary IN (
  '任务已完成', '任务执行失败', '任务等待审批', '任务等待补充信息', '任务需要你处理',
  '目标步骤遇到阻塞', '目标已完成', '项目工作项遇到阻塞', '项目工作项已交付', '条件监控已满足'
));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
  'completed', 'failed', 'approval_required', 'clarification_required', 'attention_required',
  'goal_step_blocked', 'goal_completed', 'project_work_item_blocked', 'project_work_item_delivered', 'monitor_satisfied'
));

ALTER TABLE notification_source_events
  DROP CONSTRAINT notification_source_events_check,
  DROP CONSTRAINT notification_source_events_event_kind_check,
  DROP CONSTRAINT notification_source_events_source_kind_check;
ALTER TABLE notification_source_events
  ADD CONSTRAINT notification_source_events_source_kind_check
    CHECK (source_kind IN ('goal', 'project_work_item', 'monitor')),
  ADD CONSTRAINT notification_source_events_event_kind_check
    CHECK (event_kind IN (
      'goal_step_blocked', 'goal_completed', 'project_work_item_blocked', 'project_work_item_delivered', 'monitor_satisfied'
    )),
  ADD CONSTRAINT notification_source_events_check CHECK (
    (source_kind = 'goal' AND project_id IS NULL AND event_kind IN ('goal_step_blocked', 'goal_completed')) OR
    (source_kind = 'project_work_item' AND project_id IS NOT NULL AND source_id ~ '^j[a-z0-9]{7}$' AND
      event_kind IN ('project_work_item_blocked', 'project_work_item_delivered')) OR
    (source_kind = 'monitor' AND project_id IS NULL AND source_id ~ '^n[a-z0-9]{7}$' AND event_kind = 'monitor_satisfied')
  );
