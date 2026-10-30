-- 邮箱裂变 + mailapi 收码邮箱：
--   kind: outlook（Graph 凭据）/ mailapi（mailapi.pro 取码地址，存 refresh_token 位）；
--   reg_count 该邮箱已产出的注册次数（含 local+N 裂变别名）。
-- 历史已产出邮箱记 1 次；used 状态仍可被领取，用 +N 别名继续裂变注册。
ALTER TABLE outlooks ADD COLUMN kind TEXT NOT NULL DEFAULT 'outlook';
ALTER TABLE outlooks ADD COLUMN reg_count INTEGER NOT NULL DEFAULT 0;
UPDATE outlooks SET reg_count = 1 WHERE status = 'used';
