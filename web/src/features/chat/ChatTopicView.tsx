import { ImagePreview, useImagePreview } from "./ImagePreview";
import { TopicConversation, type TopicConversationProps } from "./Topic";

export function ChatTopicView({
  onSelect,
  onCollapseTopic,
  onReplyFocus,
  ...conversation
}: TopicConversationProps & {
  onSelect: (sessionId: string) => void;
  onCollapseTopic: () => void;
  onReplyFocus: () => void;
}) {
  const preview = useImagePreview();
  return (
    <div className="chat-topic-body">
      <div
        className="chat-topic-detail"
        inert={!!preview.file}
        onFocusCapture={(event) => {
          if (
            !event.target.closest(".topic-collapse, .conversation-find-bar")
          )
            onReplyFocus();
        }}
      >
        <TopicConversation
          key={conversation.sessionId}
          {...conversation}
          onCollapseTopic={onCollapseTopic}
          onOpenSiblingTopic={onSelect}
        />
      </div>
      <ImagePreview />
    </div>
  );
}
