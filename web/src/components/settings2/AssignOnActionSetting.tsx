// Whether the person takes a ticket nobody has by answering it or changing its status.
// Saved to the account (PATCH /v1/me) as soon as it changes; the workspace's own switch is
// under Settings > Assignment, and says so here while it is off.

import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Row } from "@/components/layout";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { api } from "@/lib/api/endpoints";
import { q } from "@/lib/queries";
import { updateUser, useUser } from "@/lib/session";

export function AssignOnActionSetting() {
  const { t } = useTranslation("settings");
  const user = useUser();
  const { data: assignment } = useQuery(q.assignment());
  const save = useMutation({
    mutationFn: (assign_on_action: boolean) => api.me.update({ assign_on_action }),
    onMutate: (assign_on_action) => {
      updateUser({ ...user, assign_on_action });
      return { prev: user };
    },
    onError: (e, _v, ctx) => {
      if (ctx) updateUser(ctx.prev);
      toast.error(e);
    },
    onSuccess: (u) => updateUser(u),
  });
  return (
    <Row label={t("profile.inbox.assign")} description={t(assignment?.assign_on_action === false ? "profile.inbox.assignOffHere" : "profile.inbox.assignHint")}>
      <Switch
        checked={user.assign_on_action !== false}
        onCheckedChange={(v) => save.mutate(v)}
        disabled={save.isPending}
        aria-label={t("profile.inbox.assign")}
      />
    </Row>
  );
}
