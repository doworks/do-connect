// Shared classes for the sign-up pages and the setup wizard. Light values
// follow the approved design; the app is dark-first, so dark comes first.

export const ui = {
  page: 'min-h-screen bg-[#0a0a0b] text-white light:bg-[#F7F8FA] light:text-[#111827]',
  card: 'rounded-[16px] border border-white/[0.08] bg-white/[0.03] light:border-[#E5E7EB] light:bg-white',
  muted: 'text-white/60 light:text-[#4B5563]',
  label: 'block text-[14px] leading-[20px] font-medium text-white/80 light:text-[#374151]',
  input:
    'block w-full h-[44px] rounded-[10px] border border-white/[0.12] bg-white/[0.04] px-[14px] text-[15px] text-white placeholder:text-white/35 ' +
    'focus:outline-none focus:border-[#10b981] focus:ring-2 focus:ring-[#10b981]/30 disabled:opacity-60 ' +
    'light:border-[#D1D5DB] light:bg-white light:text-[#111827] light:placeholder:text-[#9CA3AF] light:focus:border-[#047857] light:focus:ring-[#047857]/20',
  select:
    'block w-full h-[44px] rounded-[10px] border border-white/[0.12] bg-[#141416] px-[12px] text-[15px] text-white ' +
    'focus:outline-none focus:border-[#10b981] focus:ring-2 focus:ring-[#10b981]/30 disabled:opacity-60 ' +
    'light:border-[#D1D5DB] light:bg-white light:text-[#111827] light:focus:border-[#047857] light:focus:ring-[#047857]/20',
  primary:
    'inline-flex items-center justify-center gap-[10px] h-[52px] rounded-[10px] bg-[#047857] px-[24px] text-[16px] leading-[24px] font-semibold text-white ' +
    'transition-colors hover:bg-[#065f46] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#047857]/50 focus-visible:ring-offset-2 ' +
    'focus-visible:ring-offset-[#0a0a0b] light:focus-visible:ring-offset-white disabled:opacity-60 disabled:cursor-not-allowed',
  link: 'text-[15px] font-medium underline underline-offset-2 text-emerald-400 hover:text-emerald-300 light:text-[#047857] light:hover:text-[#065f46]',
  quietLink: 'text-[15px] font-medium underline underline-offset-2 text-white/70 hover:text-white light:text-[#374151] light:hover:text-[#111827]',
  error: 'text-[14px] leading-[20px] text-red-400 light:text-red-700',
  outlineButton:
    'text-[14px] leading-[1.2] rounded-[8px] border border-white/[0.15] px-[14px] py-[8px] text-white/80 hover:bg-white/[0.06] light:border-[#D1D5DB] light:text-[#374151] light:hover:bg-gray-50',
  textButton: 'text-[14px] leading-[1.2] text-white/80 hover:text-white light:text-[#374151] light:hover:text-[#111827]'
}
