import { UserAvatar } from '@/components/user-avatar';
import { roleLabel } from '@/lib/format';
import type { User } from '@/types';

export function UserInfo({
    user,
    showEmail = false,
    showRole = false,
}: {
    user: User;
    showEmail?: boolean;
    showRole?: boolean;
}) {
    return (
        <>
            <UserAvatar
                user={user}
                className="text-sm ring-2 ring-background"
            />
            <div className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-semibold">{user.name}</span>
                {showRole && (
                    <span className="truncate text-xs text-muted-foreground">
                        {roleLabel(user.role)}
                    </span>
                )}
                {showEmail && (
                    <span className="truncate text-xs text-muted-foreground">
                        {user.email}
                    </span>
                )}
            </div>
        </>
    );
}
