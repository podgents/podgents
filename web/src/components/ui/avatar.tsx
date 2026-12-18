import * as AvatarPrimitive from "@radix-ui/react-avatar"
import { styled } from "./_factory"
export const Avatar = /*#__PURE__*/ styled(AvatarPrimitive.Root, "relative flex shrink-0 overflow-hidden rounded-full")
export const AvatarImage = /*#__PURE__*/ styled(AvatarPrimitive.Image, "aspect-square h-full w-full object-cover")
export const AvatarFallback = /*#__PURE__*/ styled(AvatarPrimitive.Fallback, "grid h-full w-full place-items-center rounded-full")
