import { ImagePreview, useImagePreview } from "./ImagePreview";
import { TopicConversation, type TopicConversationProps } from "./Topic";

export function ChatTopicView({
  onSelect,
  onCollapseTopic,
  ...conversation
}: TopicConversationProps & {
  onSelect: (sessionId: string) => void;
  onCollapseTopic: () => void;
}) {
  const preview = useImagePreview();
  return (
    <div className="chat-topic-body">
      <div className="chat-topic-detail" inert={!!preview.file}>
        <TopicConversation
          {...conversation}
          onCollapseTopic={onCollapseTopic}
          onOpenSiblingTopic={onSelect}
        />
      </div>
      <ImagePreview />
    </div>
  );
}
