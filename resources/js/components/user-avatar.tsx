import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar';
import { useInitials } from '@/hooks/use-initials';
import { cn } from '@/lib/utils';

/** An account's Gravatar photo, or its initials when it has none. */
export function UserAvatar({
    user,
    className,
}: {
    user: { name: string; avatar?: string };
    className?: string;
}) {
    const getInitials = useInitials();

    return (
        <Avatar className={cn('size-9 text-xs', className)}>
            <AvatarImage src={user.avatar} alt="" />
            <AvatarFallback className="rayxo-brand-gradient font-semibold text-white">
                {getInitials(user.name)}
            </AvatarFallback>
        </Avatar>
    );
}
